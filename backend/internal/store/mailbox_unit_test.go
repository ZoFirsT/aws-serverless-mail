package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// queryDB answers Query with a fixed result and records the input.
type queryDB struct {
	conflictDB
	out *dynamodb.QueryOutput
	err error
	in  *dynamodb.QueryInput
}

func (f *queryDB) Query(_ context.Context, in *dynamodb.QueryInput, _ ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	f.in = in
	return f.out, f.err
}

func messageRow(uid int64) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"folderId": str("inbox"), "uid": num(uid)}
}

func TestListMessages_StartsBelowTheCursor(t *testing.T) {
	db := &queryDB{out: &dynamodb.QueryOutput{}}
	s := New(db, "table")

	if _, err := s.ListMessages(context.Background(), "u1", "inbox", 5, 2); err != nil {
		t.Fatal(err)
	}

	start := db.in.ExclusiveStartKey
	if stringAttr(start, "PK") != "USR#u1" || stringAttr(start, "SK") != "MSG#inbox#0000000005" {
		t.Errorf("ExclusiveStartKey = %v, want the cursor's key in u1's partition", start)
	}
	if *db.in.ScanIndexForward || *db.in.Limit != 2 {
		t.Errorf("query = %+v, want descending with limit 2", db.in)
	}
}

func TestListMessages_StartsAtTheNewestWithoutACursor(t *testing.T) {
	db := &queryDB{out: &dynamodb.QueryOutput{}}

	if _, err := New(db, "table").ListMessages(context.Background(), "u1", "inbox", 0, 2); err != nil {
		t.Fatal(err)
	}

	if db.in.ExclusiveStartKey != nil {
		t.Errorf("ExclusiveStartKey = %v, want none", db.in.ExclusiveStartKey)
	}
}

func TestListMessages_NextUID(t *testing.T) {
	more := map[string]types.AttributeValue{"PK": str("USR#u1"), "SK": str("MSG#inbox#0000000003")}
	tests := []struct {
		name string
		out  *dynamodb.QueryOutput
		want int64
	}{
		{name: "more pages", out: &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{messageRow(4), messageRow(3)}, LastEvaluatedKey: more}, want: 3},
		{name: "last page", out: &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{messageRow(2)}}, want: 0},
		{name: "empty page with a key", out: &dynamodb.QueryOutput{LastEvaluatedKey: more}, want: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			page, err := New(&queryDB{out: tt.out}, "table").ListMessages(context.Background(), "u1", "inbox", 0, 2)

			if err != nil || page.NextUID != tt.want {
				t.Errorf("NextUID = %d, %v; want %d", page.NextUID, err, tt.want)
			}
		})
	}
}

func TestListMessages_WrapsErrors(t *testing.T) {
	boom := errors.New("throttled")
	broken := &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{{"uid": str("not a number")}}}

	_, queryErr := New(&queryDB{err: boom}, "table").ListMessages(context.Background(), "u1", "inbox", 0, 2)
	_, decodeErr := New(&queryDB{out: broken}, "table").ListMessages(context.Background(), "u1", "inbox", 0, 2)

	if !errors.Is(queryErr, boom) {
		t.Errorf("query error = %v, want it wrapped", queryErr)
	}
	if decodeErr == nil {
		t.Error("decode error = nil, want an error")
	}
}

func TestMessages_EncodeMissingListsAsEmpty(t *testing.T) {
	page, err := New(&queryDB{out: &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{messageRow(1)}}}, "table").
		ListMessages(context.Background(), "u1", "inbox", 0, 2)
	if err != nil {
		t.Fatal(err)
	}

	b, err := json.Marshal(page.Messages[0])

	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	for _, field := range []string{"flags", "from", "to"} {
		if list, ok := m[field].([]any); !ok || len(list) != 0 {
			t.Errorf("%s = %v, want []", field, m[field])
		}
	}
}
