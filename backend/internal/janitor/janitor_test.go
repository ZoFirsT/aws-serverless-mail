package janitor

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ZoFirsT/aws-serverless-mail/backend/internal/store"
)

var (
	now = time.Date(2027, 1, 31, 20, 0, 0, 0, time.UTC)
	old = now.AddDate(0, 0, -KeepDays).Add(-time.Second)
)

type fakeBucket struct {
	objects map[string]time.Time
	// calls records the deletes, in order.
	calls   [][]string
	listErr error
	// failAt makes the nth delete fail, counted from 1.
	failAt int
	// listed runs after each prefix is listed.
	listed func()
}

func (b *fakeBucket) List(_ context.Context, prefix string, visit func([]Object) error) error {
	if b.listErr != nil {
		return b.listErr
	}
	// One object a page, so that a run has to put pages together.
	for _, key := range slices.Sorted(maps.Keys(b.objects)) {
		if strings.HasPrefix(key, prefix) {
			if err := visit([]Object{{Key: key, Modified: b.objects[key]}}); err != nil {
				return err
			}
		}
	}
	if b.listed != nil {
		b.listed()
	}
	return nil
}

func (b *fakeBucket) Delete(_ context.Context, keys []string) error {
	b.calls = append(b.calls, keys)
	if len(b.calls) == b.failAt {
		return errors.New("slow down")
	}
	for _, key := range keys {
		delete(b.objects, key)
	}
	return nil
}

func (b *fakeBucket) keys() []string { return slices.Sorted(maps.Keys(b.objects)) }

type fakeRecords struct {
	use store.BlobUse
	// again is what the second scan finds, when it differs from the first.
	again     *store.BlobUse
	scans     int
	err       error
	againErr  error
	inUse     map[string]bool
	forgotten []string
	forgetErr error
}

func (r *fakeRecords) BlobUse(context.Context) (store.BlobUse, error) {
	r.scans++
	if r.scans == 2 && r.againErr != nil {
		return store.BlobUse{}, r.againErr
	}
	if r.scans == 2 && r.again != nil {
		return *r.again, nil
	}
	return r.use, r.err
}

func (r *fakeRecords) ForgetBlob(_ context.Context, key string) (bool, error) {
	if r.forgetErr != nil || r.inUse[key] {
		return false, r.forgetErr
	}
	r.forgotten = append(r.forgotten, key)
	return true, nil
}

func fixture(objects map[string]time.Time, kept []string, refs map[string]int64) (Janitor, *fakeBucket, *fakeRecords, *bytes.Buffer) {
	bucket, records, logs := &fakeBucket{objects: objects}, &fakeRecords{use: store.BlobUse{Kept: map[string]bool{}, Refs: refs}}, &bytes.Buffer{}
	for _, key := range kept {
		records.use.Kept[key] = true
	}
	return Janitor{Bucket: bucket, Records: records, Now: func() time.Time { return now }, Log: slog.New(slog.NewJSONHandler(logs, nil))}, bucket, records, logs
}

func TestRun_DeletesOnlyMailNobodyUses(t *testing.T) {
	objects := map[string]time.Time{
		"inbound/used": old, "parsed/used.json": old,
		"inbound/released": old, "parsed/released.json": old,
		"outbound/sent": old, "envelopes/sent.json": old, "parsed/sent.json": old,
		"outbound/released": old, "envelopes/released.json": old,
		"outbound/autoreply": old, "envelopes/autoreply.json": old, "parsed/autoreply.json": old,
		"dsn/dsn-1": old, "parsed/dsn-1.json": old,
		"drafts/01D": old, "parsed/draft-01D.json": old,
		"tmp/uploads/u1/x": old, "other/y": old,
	}
	kept := []string{"inbound/used", "outbound/sent"}
	refs := map[string]int64{"inbound/used": 2, "outbound/sent": 1, "inbound/released": 0, "outbound/released": 0, "dsn/dsn-1": 0, "drafts/01D": 0}
	j, bucket, records, _ := fixture(objects, kept, refs)

	sum, err := j.Run(context.Background())

	if err != nil || sum != (Summary{Kept: 2, Deleted: 5}) {
		t.Errorf("Run = %+v, %v", sum, err)
	}
	want := []string{"envelopes/sent.json", "inbound/used", "other/y", "outbound/sent", "parsed/sent.json", "parsed/used.json", "tmp/uploads/u1/x"}
	if got := bucket.keys(); !reflect.DeepEqual(got, want) {
		t.Errorf("left %v\nwant %v", got, want)
	}
	// An automatic reply to the outside never reached a mailbox: no count.
	slices.Sort(records.forgotten)
	if want := []string{"drafts/01D", "dsn/dsn-1", "inbound/released", "outbound/released"}; !reflect.DeepEqual(records.forgotten, want) {
		t.Errorf("forgot the counts of %v, want %v", records.forgotten, want)
	}
}

func TestRun_LeavesWhatItCannotBeSureOf(t *testing.T) {
	for name, c := range map[string]struct {
		key      string
		modified time.Time
		kept     bool
		refs     map[string]int64
		want     Summary
		logged   bool
	}{
		"released today, but its queue may still hold it": {"inbound/a", now.AddDate(0, 0, -KeepDays), false, map[string]int64{"inbound/a": 0}, Summary{Young: 1}, false},
		"a count with no message":                         {"inbound/a", old, false, map[string]int64{"inbound/a": 1}, Summary{Mismatched: 1}, true},
		"a message whose count is zero":                   {"outbound/a", old, true, map[string]int64{"outbound/a": 0}, Summary{Mismatched: 1}, true},
		"a message from before mail was counted":          {"inbound/a", old, true, map[string]int64{"inbound/b": 1}, Summary{Kept: 1}, false},
		"received mail that no mailbox ever got":          {"inbound/a", old, false, map[string]int64{"inbound/b": 1}, Summary{Unclaimed: 1}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var kept []string
			if c.kept {
				kept = []string{c.key}
			}
			j, bucket, records, logs := fixture(map[string]time.Time{c.key: c.modified}, kept, c.refs)

			sum, err := j.Run(context.Background())

			if err != nil || sum != c.want || len(bucket.calls) != 0 || len(records.forgotten) != 0 {
				t.Errorf("Run = %+v, %v; deletes %v, forgot %v; want %+v and nothing deleted", sum, err, bucket.calls, records.forgotten, c.want)
			}
			if got := strings.Contains(logs.String(), `"key":"`+c.key+`"`); got != c.logged {
				t.Errorf("named in the log: %v, want %v\n%s", got, c.logged, logs)
			}
		})
	}
}

func TestRun_StopsBeforeDeletingWithoutAWholeAnswer(t *testing.T) {
	down := errors.New("table busy")
	for name, spoil := range map[string]func(*Janitor, *fakeBucket, *fakeRecords){
		"the table cannot be read":       func(_ *Janitor, _ *fakeBucket, r *fakeRecords) { r.err = down },
		"the bucket cannot be read":      func(_ *Janitor, b *fakeBucket, _ *fakeRecords) { b.listErr = down },
		"the table cannot be read again": func(_ *Janitor, _ *fakeBucket, r *fakeRecords) { r.againErr = down },
	} {
		j, bucket, records, _ := fixture(map[string]time.Time{"outbound/a": old}, nil, map[string]int64{"outbound/a": 0})
		spoil(&j, bucket, records)

		if _, err := j.Run(context.Background()); !errors.Is(err, down) || len(bucket.calls) != 0 {
			t.Errorf("%s: %v, deletes %v", name, err, bucket.calls)
		}
	}

	// The wrong table, or a new installation: nothing to judge by.
	j, bucket, _, _ := fixture(map[string]time.Time{"outbound/a": old}, nil, nil)
	if sum, err := j.Run(context.Background()); err != nil || sum != (Summary{}) || len(bucket.calls) != 0 {
		t.Errorf("with no count at all: %+v, %v, deletes %v", sum, err, bucket.calls)
	}
}

func TestRun_DeletesTheRawMailLastSoThatTheNextRunFindsIt(t *testing.T) {
	objects := map[string]time.Time{"outbound/a": old, "parsed/a.json": old, "envelopes/a.json": old}
	j, bucket, records, _ := fixture(objects, nil, map[string]int64{"outbound/a": 0})
	bucket.failAt = 2

	if _, err := j.Run(context.Background()); err == nil {
		t.Fatal("a failed delete was not reported")
	}
	if got := bucket.keys(); !reflect.DeepEqual(got, []string{"outbound/a"}) || len(records.forgotten) != 0 {
		t.Fatalf("after the failure: objects %v, forgot %v; want the raw mail and its count", got, records.forgotten)
	}

	if sum, err := j.Run(context.Background()); err != nil || sum.Deleted != 1 || len(bucket.objects) != 0 || len(records.forgotten) != 1 {
		t.Errorf("the next run = %+v, %v; objects %v", sum, err, bucket.keys())
	}
}

func TestRun_ForgetsTheCountsOfMailThatIsGone(t *testing.T) {
	refs := map[string]int64{"drafts/replaced": 0, "inbound/used": 1, "inbound/lost": 1, "inbound/new": 0}
	j, _, records, _ := fixture(map[string]time.Time{"inbound/used": old, "inbound/new": now}, []string{"inbound/used"}, refs)

	sum, err := j.Run(context.Background())

	if err != nil || sum.Forgotten != 1 || !reflect.DeepEqual(records.forgotten, []string{"drafts/replaced"}) {
		t.Errorf("Run = %+v, %v; forgot %v, want only the replaced draft", sum, err, records.forgotten)
	}

	records.forgetErr = errors.New("table busy")
	if _, err := j.Run(context.Background()); !errors.Is(err, records.forgetErr) {
		t.Errorf("Run = %v, want the failure", err)
	}
}

func TestRun_DeletesInBatches(t *testing.T) {
	objects, refs := map[string]time.Time{}, map[string]int64{}
	for i := range batch + 1 {
		key := "inbound/" + strconv.Itoa(i)
		objects[key], refs[key] = old, 0
	}
	j, bucket, _, _ := fixture(objects, nil, refs)

	sum, err := j.Run(context.Background())

	if err != nil || sum.Deleted != batch+1 || len(bucket.calls) != 4 || len(bucket.calls[1]) != batch {
		t.Errorf("Run = %+v, %v in %d deletes", sum, err, len(bucket.calls))
	}
}

func TestRun_FailsWhenOutOfTimeSoThatSomebodyHears(t *testing.T) {
	refs := map[string]int64{"inbound/a": 0, "drafts/gone": 0}
	j, bucket, records, _ := fixture(map[string]time.Time{"inbound/a": old}, nil, refs)
	ctx, cancel := context.WithTimeout(context.Background(), timeToStop/2)
	defer cancel()

	sum, err := j.Run(ctx)

	if !errors.Is(err, errStopped) || sum.Deleted != 0 || len(bucket.calls) != 0 || len(records.forgotten) != 0 {
		t.Errorf("Run = %+v, %v; deletes %v, forgot %v", sum, err, bucket.calls, records.forgotten)
	}
}

// A message moved while the table is scanned can be missed. Sent mail from
// before mail was counted then looks unused to that scan.
func TestRun_DeletesNothingThatTheSecondScanFindsInUse(t *testing.T) {
	for name, again := range map[string]store.BlobUse{
		"moved during the first scan":     {Kept: map[string]bool{"outbound/a": true}, Refs: map[string]int64{"inbound/b": 1}},
		"delivered again in the meantime": {Refs: map[string]int64{"outbound/a": 1}},
	} {
		j, bucket, records, _ := fixture(map[string]time.Time{"outbound/a": old}, nil, map[string]int64{"inbound/b": 1})
		records.again = &again

		if sum, err := j.Run(context.Background()); err != nil || sum != (Summary{Kept: 1}) || len(bucket.calls) != 0 {
			t.Errorf("%s: Run = %+v, %v; deletes %v", name, sum, err, bucket.calls)
		}
	}
}

func TestRun_ReadsTheTableAfterTheBucketAndOnlyOnceIfAllIsInUse(t *testing.T) {
	j, bucket, records, _ := fixture(map[string]time.Time{"outbound/a": old}, []string{"outbound/a"}, map[string]int64{"outbound/a": 1})
	bucket.listed = func() {
		if records.scans != 0 {
			t.Error("the table was read before the whole bucket was listed: mail delivered in between would look unused")
		}
	}

	if sum, err := j.Run(context.Background()); err != nil || sum != (Summary{Kept: 1}) || records.scans != 1 {
		t.Errorf("Run = %+v, %v in %d scans", sum, err, records.scans)
	}
}

func TestRun_TellsWhenDeletedMailIsInUseAgain(t *testing.T) {
	j, _, records, _ := fixture(map[string]time.Time{"outbound/a": old}, nil, map[string]int64{"outbound/a": 0})
	records.inUse = map[string]bool{"outbound/a": true}

	if _, err := j.Run(context.Background()); !errors.Is(err, errInUse) || !strings.Contains(err.Error(), "outbound/a") {
		t.Errorf("Run = %v, want it to name the mail to restore", err)
	}
}

func TestRun_GoesOnAfterABatchThatFails(t *testing.T) {
	objects, refs := map[string]time.Time{}, map[string]int64{"drafts/gone": 0}
	for i := range batch + 1 {
		key := "inbound/" + strconv.Itoa(i)
		objects[key], refs[key] = old, 0
	}
	j, bucket, records, _ := fixture(objects, nil, refs)
	bucket.failAt = 1

	sum, err := j.Run(context.Background())

	if err == nil || sum.Deleted != 1 || sum.Forgotten != 1 || len(records.forgotten) != 2 {
		t.Errorf("Run = %+v, %v; want the failure told, and the rest done", sum, err)
	}
}
