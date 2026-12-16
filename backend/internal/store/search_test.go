package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

// searchBox delivers messages with the given subjects to bob's inbox, UIDs 1..n.
func searchBox(t *testing.T, subjects ...string) (*Store, string) {
	t.Helper()
	s, _ := newTestStore(t)
	host(t, s, "company-a.com")
	user := mustCreateUser(t, s, "bob@company-a.com", 0)
	for i, subject := range subjects {
		d := delivery(user.ID, fmt.Sprintf("ses-%d", i+1), fmt.Sprintf("m%d@example.com", i+1))
		d.Message.Subject = subject
		d.Message.Text = "body"
		if _, err := s.Deliver(context.Background(), d); err != nil {
			t.Fatalf("Deliver: %v", err)
		}
	}
	return s, user.ID
}

func TestSearchMessages_FindsEveryWordNewestFirst(t *testing.T) {
	s, user := searchBox(t, "Quarterly report", "Lunch on Friday", "รายงานประจำไตรมาส report", "Report draft")

	page, err := s.SearchMessages(context.Background(), user, "inbox", []string{"report"}, 0, 50)

	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	if got := uids(page.Messages); !slices.Equal(got, []int64{4, 3, 1}) || page.NextUID != 0 {
		t.Errorf("found %v (next %d), want [4 3 1] and no more", got, page.NextUID)
	}
	if page.Messages[0].Subject != "Report draft" {
		t.Errorf("first = %+v", page.Messages[0])
	}
}

func TestSearchMessages_MatchesAllTheWordsAndThai(t *testing.T) {
	s, user := searchBox(t, "Quarterly report", "รายงานประจำไตรมาส report", "Report draft")

	thai, err := s.SearchMessages(context.Background(), user, "inbox", []string{"ไตรมาส"}, 0, 50)
	if err != nil || !slices.Equal(uids(thai.Messages), []int64{2}) {
		t.Errorf("Thai search = %v, %v; want [2]", uids(thai.Messages), err)
	}
	both, err := s.SearchMessages(context.Background(), user, "inbox", []string{"report", "quarterly"}, 0, 50)
	if err != nil || !slices.Equal(uids(both.Messages), []int64{1}) {
		t.Errorf("two words = %v, %v; want [1]", uids(both.Messages), err)
	}
	// The sender is searched too.
	sender, err := s.SearchMessages(context.Background(), user, "inbox", []string{"alice@example.com"}, 0, 50)
	if err != nil || len(sender.Messages) != 3 {
		t.Errorf("by sender = %v, %v; want all 3", uids(sender.Messages), err)
	}
}

func TestSearchMessages_ContinuesWhereItStopped(t *testing.T) {
	subjects := make([]string, 7)
	for i := range subjects {
		subjects[i] = fmt.Sprintf("invoice %d", i+1)
	}
	s, user := searchBox(t, subjects...)
	s.searchPageItems = 2

	first, err := s.SearchMessages(context.Background(), user, "inbox", []string{"invoice"}, 0, 3)
	if err != nil {
		t.Fatalf("first page: %v", err)
	}
	second, err := s.SearchMessages(context.Background(), user, "inbox", []string{"invoice"}, first.NextUID, 50)
	if err != nil {
		t.Fatalf("second page: %v", err)
	}

	got := append(uids(first.Messages), uids(second.Messages)...)
	if !slices.Equal(got, []int64{7, 6, 5, 4, 3, 2, 1}) || first.NextUID == 0 || second.NextUID != 0 {
		t.Errorf("pages %v then %v (next %d, %d)", uids(first.Messages), uids(second.Messages), first.NextUID, second.NextUID)
	}
}

func TestSearchMessages_ReadsABoundedPartOfAHugeFolderPerCall(t *testing.T) {
	subjects := make([]string, 9)
	for i := range subjects {
		subjects[i] = "nothing to see"
	}
	s, user := searchBox(t, subjects...)
	s.searchPageItems, s.searchMaxPages = 2, 2

	page, err := s.SearchMessages(context.Background(), user, "inbox", []string{"needle"}, 0, 50)

	// Four messages read, none found: the caller may go on from UID 6.
	if err != nil || len(page.Messages) != 0 || page.NextUID != 6 || page.Scanned != 4 {
		t.Errorf("page = %+v, %v; want nothing yet, next 6, 4 scanned", page, err)
	}
}

func TestSearchMessages_RefusesBadInput(t *testing.T) {
	s, user := searchBox(t)
	for _, tc := range []struct {
		folder string
		terms  []string
		before int64
		limit  int32
	}{
		{"in#box", []string{"x"}, 0, 10}, {"inbox", nil, 0, 10}, {"inbox", []string{""}, 0, 10},
		{"inbox", []string{"x"}, -1, 10}, {"inbox", []string{"x"}, 0, 0},
	} {
		if _, err := s.SearchMessages(context.Background(), user, tc.folder, tc.terms, tc.before, tc.limit); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("SearchMessages(%+v) = %v, want ErrInvalidKey", tc, err)
		}
	}
}

func TestSearchMessages_ReturnsNoMoreThanTheLimit(t *testing.T) {
	subjects := make([]string, 6)
	for i := range subjects {
		subjects[i] = "invoice"
	}
	s, user := searchBox(t, subjects...)

	first, err := s.SearchMessages(context.Background(), user, "inbox", []string{"invoice"}, 0, 4)
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}
	rest, err := s.SearchMessages(context.Background(), user, "inbox", []string{"invoice"}, first.NextUID, 4)
	if err != nil {
		t.Fatalf("SearchMessages: %v", err)
	}

	if !slices.Equal(uids(first.Messages), []int64{6, 5, 4, 3}) || first.NextUID != 3 || !slices.Equal(uids(rest.Messages), []int64{2, 1}) {
		t.Errorf("pages %v (next %d) then %v", uids(first.Messages), first.NextUID, uids(rest.Messages))
	}
}
