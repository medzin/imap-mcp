package imap

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
)

func TestSearchMessagesInvalidInput(t *testing.T) {
	client := New(Config{})
	for _, tt := range []struct {
		opts SearchOptions
		want error
	}{
		{SearchOptions{Limit: new(0)}, ErrInvalidPage},
		{SearchOptions{Limit: new(101)}, ErrInvalidPage},
		{SearchOptions{Cursor: &SearchCursor{MaxUID: 1}}, ErrInvalidPage},
		{SearchOptions{Cursor: &SearchCursor{UIDValidity: 1}}, ErrInvalidPage},
		{SearchOptions{Folder: new("")}, ErrInvalidSearch},
		{SearchOptions{Folder: new("bad\nname")}, ErrInvalidSearch},
		{SearchOptions{Body: "bad\x00text"}, ErrInvalidSearch},
		{SearchOptions{SentSince: new("2025-02-29")}, ErrInvalidDates},
		{SearchOptions{SentBefore: new("invalid")}, ErrInvalidDates},
		{SearchOptions{SentSince: new("2025-02-02"), SentBefore: new("2025-02-01")}, ErrInvalidDates},
	} {
		if _, err := client.SearchMessages(t.Context(), tt.opts); !errors.Is(err, tt.want) {
			t.Errorf("SearchMessages(%+v) returned %v, want %v", tt.opts, err, tt.want)
		}
	}
}

func TestMessageDateNegativeOffset(t *testing.T) {
	zone := time.FixedZone("", -24*60*60)
	date := time.Date(2024, 12, 31, 12, 0, 0, 0, zone)
	if got := messageDate(date); got == nil || *got != date.UTC() {
		t.Errorf("got %v, want %v", got, date.UTC())
	}
	if got := messageDate(time.Date(9999, 12, 31, 12, 0, 0, 0, zone)); got != nil {
		t.Errorf("expected no date for UTC year 10000, got %v", got)
	}
}

func TestSearchPage(t *testing.T) {
	uids := imap.UIDSet{{Start: 1, Stop: 3}, {Start: 8, Stop: 9}}
	for _, tt := range []struct {
		limit int
		page  string
		next  imap.UID
	}{
		{1, "9", 8},
		{2, "8:9", 3},
		{3, "3,8:9", 2},
		{5, "1:3,8:9", 0},
	} {
		page, next := searchPage(uids, tt.limit)
		if page.String() != tt.page || next != tt.next {
			t.Errorf("limit %d: got %s, next %d; want %s, next %d", tt.limit, page, next, tt.page, tt.next)
		}
	}

	page, next := searchPage(imap.UIDSet{{Start: 1, Stop: math.MaxUint32}}, 100)
	if !page.Contains(math.MaxUint32) || page.Contains(next) || next != math.MaxUint32-100 {
		t.Errorf("unexpected page at maximum UID: %s, next %d", page, next)
	}
}
