package imap

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

type SearchOptions struct {
	Folder     *string       `json:"folder,omitempty" jsonschema:"Full folder name from list_folders (default INBOX)"`
	Sender     string        `json:"sender,omitempty" jsonschema:"From header"`
	Recipient  string        `json:"recipient,omitempty" jsonschema:"To, Cc or Bcc header"`
	Subject    string        `json:"subject,omitempty"`
	Body       string        `json:"body,omitempty"`
	SentSince  *string       `json:"sent_since,omitempty" jsonschema:"Inclusive sent date (YYYY-MM-DD)"`
	SentBefore *string       `json:"sent_before,omitempty" jsonschema:"Exclusive sent date (YYYY-MM-DD)"`
	Seen       *bool         `json:"seen,omitempty" jsonschema:"True for read messages, false for unread"`
	Answered   *bool         `json:"answered,omitempty"`
	Flagged    *bool         `json:"flagged,omitempty"`
	Deleted    *bool         `json:"deleted,omitempty"`
	Draft      *bool         `json:"draft,omitempty"`
	Limit      *int          `json:"limit,omitempty" jsonschema:"Page size from 1 to 100 (default 20)"`
	Cursor     *SearchCursor `json:"cursor,omitempty" jsonschema:"Copy next_cursor from the previous page"`
}

type SearchCursor struct {
	MaxUID      imap.UID `json:"max_uid"`
	UIDValidity uint32   `json:"uid_validity"`
}

type SearchResult struct {
	UIDValidity uint32        `json:"uid_validity"`
	Messages    []Message     `json:"messages"`
	NextCursor  *SearchCursor `json:"next_cursor,omitempty"`
}

type Message struct {
	UID       imap.UID    `json:"uid"`
	MessageID string      `json:"message_id"`
	Subject   string      `json:"subject"`
	From      []string    `json:"from"`
	To        []string    `json:"to"`
	Cc        []string    `json:"cc"`
	Bcc       []string    `json:"bcc"`
	Date      *time.Time  `json:"date"`
	Flags     []imap.Flag `json:"flags"`
	Size      int64       `json:"size"`
}

func (c *Client) SearchMessages(ctx context.Context, opts SearchOptions) (SearchResult, error) {
	folder := "INBOX"
	if opts.Folder != nil {
		folder = *opts.Folder
	}
	limit := 20
	if opts.Limit != nil {
		limit = *opts.Limit
	}
	if limit < 1 || limit > 100 {
		return SearchResult{}, ErrInvalidPage
	}
	if opts.Cursor != nil && (opts.Cursor.MaxUID == 0 || opts.Cursor.UIDValidity == 0) {
		return SearchResult{}, ErrInvalidPage
	}
	if !validFolder(folder) {
		return SearchResult{}, ErrInvalidSearch
	}
	criteria, err := opts.criteria()
	if err != nil {
		return SearchResult{}, err
	}

	var result SearchResult
	err = c.withConn(ctx, func(client *imapclient.Client, _ imap.CapSet) error {
		selected, err := client.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
		if err != nil {
			return ErrExamine.wrap(err)
		}
		if selected.UIDValidity == 0 {
			return ErrExamine
		}
		if opts.Cursor != nil && opts.Cursor.UIDValidity != selected.UIDValidity {
			return ErrFolderChanged
		}
		data, err := client.UIDSearch(criteria, nil).Wait()
		if err != nil {
			return ErrSearch.wrap(err)
		}
		uids, ok := data.All.(imap.UIDSet)
		if (!ok && data.All != nil) || uids.Dynamic() {
			return ErrSearch
		}
		page, next := searchPage(uids, limit)
		messages, err := fetchMessages(client, page)
		if err != nil {
			return err
		}
		result = SearchResult{UIDValidity: selected.UIDValidity, Messages: messages}
		if next != 0 {
			result.NextCursor = &SearchCursor{MaxUID: next, UIDValidity: selected.UIDValidity}
		}
		return nil
	})
	if err != nil {
		return SearchResult{}, err
	}
	slices.SortFunc(result.Messages, func(a, b Message) int { return cmp.Compare(b.UID, a.UID) })
	return result, nil
}

func fetchMessages(client *imapclient.Client, page imap.UIDSet) ([]Message, error) {
	messages := []Message{}
	if len(page) == 0 {
		return messages, nil
	}
	cmd := client.Fetch(page, &imap.FetchOptions{Envelope: true, Flags: true, RFC822Size: true})
	var metadataErr error
	for data := cmd.Next(); data != nil; data = cmd.Next() {
		m, ok := readMessage(data)
		if !ok {
			messages = nil
			metadataErr = ErrFetch
			break
		}
		messages = append(messages, m)
	}
	if err := cmd.Close(); err != nil {
		return nil, ErrFetch.wrap(err)
	}
	return messages, metadataErr
}

// Collect loses the distinction between omitted fields and FLAGS () or RFC822.SIZE 0.
func readMessage(data *imapclient.FetchMessageData) (Message, bool) {
	var m Message
	var env *imap.Envelope
	var hasSize bool
	for item := data.Next(); item != nil; item = data.Next() {
		switch v := item.(type) {
		case imapclient.FetchItemDataUID:
			m.UID = v.UID
		case imapclient.FetchItemDataEnvelope:
			env = v.Envelope
		case imapclient.FetchItemDataFlags:
			m.Flags = append([]imap.Flag{}, v.Flags...)
		case imapclient.FetchItemDataRFC822Size:
			m.Size, hasSize = v.Size, true
		}
	}
	if m.UID == 0 || env == nil || m.Flags == nil || !hasSize {
		return Message{}, false
	}
	m.MessageID, m.Subject, m.Date = env.MessageID, env.Subject, messageDate(env.Date)
	m.From, m.To, m.Cc, m.Bcc = addresses(env.From), addresses(env.To), addresses(env.Cc), addresses(env.Bcc)
	return m, true
}

func messageDate(date time.Time) *time.Time {
	if date.IsZero() {
		return nil
	}
	// Email permits offsets such as +2400 that RFC 3339 cannot represent.
	if _, offset := date.Zone(); offset <= -86400 || offset >= 86400 {
		date = date.UTC()
		if date.Year() < 0 || date.Year() > 9999 {
			return nil
		}
	}
	return &date
}

// Walk the sorted ranges backwards without expanding every match in a large folder.
func searchPage(uids imap.UIDSet, limit int) (imap.UIDSet, imap.UID) {
	var page imap.UIDSet
	for _, r := range slices.Backward(uids) {
		for uid := r.Stop; uid >= r.Start; uid-- {
			if limit == 0 {
				return page, uid
			}
			page.AddNum(uid)
			limit--
		}
	}
	return page, 0
}

func addresses(list []imap.Address) []string {
	out := make([]string, 0, len(list))
	for _, addr := range list {
		if email := addr.Addr(); email != "" {
			out = append(out, email)
		}
	}
	return out
}

func (opts SearchOptions) criteria() (*imap.SearchCriteria, error) {
	for _, s := range []string{opts.Sender, opts.Recipient, opts.Subject, opts.Body} {
		if strings.ContainsAny(s, "\x00\r\n") {
			return nil, ErrInvalidSearch
		}
	}
	var c imap.SearchCriteria
	if opts.Cursor != nil {
		c.UID = []imap.UIDSet{{{Start: 1, Stop: opts.Cursor.MaxUID}}}
	}
	if opts.Sender != "" {
		c.Header = append(c.Header, imap.SearchCriteriaHeaderField{Key: "From", Value: opts.Sender})
	}
	if opts.Subject != "" {
		c.Header = append(c.Header, imap.SearchCriteriaHeaderField{Key: "Subject", Value: opts.Subject})
	}
	if opts.Recipient != "" {
		header := func(key string) imap.SearchCriteria {
			return imap.SearchCriteria{Header: []imap.SearchCriteriaHeaderField{{Key: key, Value: opts.Recipient}}}
		}
		ccOrBcc := imap.SearchCriteria{Or: [][2]imap.SearchCriteria{{header("Cc"), header("Bcc")}}}
		c.Or = [][2]imap.SearchCriteria{{header("To"), ccOrBcc}}
	}
	if opts.Body != "" {
		c.Body = []string{opts.Body}
	}
	addFlag := func(flag imap.Flag, set *bool) {
		if set == nil {
			return
		}
		if *set {
			c.Flag = append(c.Flag, flag)
		} else {
			c.NotFlag = append(c.NotFlag, flag)
		}
	}
	addFlag(imap.FlagSeen, opts.Seen)
	addFlag(imap.FlagAnswered, opts.Answered)
	addFlag(imap.FlagFlagged, opts.Flagged)
	addFlag(imap.FlagDeleted, opts.Deleted)
	addFlag(imap.FlagDraft, opts.Draft)

	for _, date := range []struct {
		input  *string
		target *time.Time
	}{{opts.SentSince, &c.SentSince}, {opts.SentBefore, &c.SentBefore}} {
		if date.input == nil {
			continue
		}
		d, err := time.Parse(time.DateOnly, *date.input)
		if err != nil {
			return nil, ErrInvalidDates.wrap(err)
		}
		if d.IsZero() || d.Year() == 0 {
			return nil, ErrInvalidDates
		}
		*date.target = d
	}
	if !c.SentBefore.IsZero() && !c.SentSince.Before(c.SentBefore) {
		return nil, ErrInvalidDates
	}
	return &c, nil
}
