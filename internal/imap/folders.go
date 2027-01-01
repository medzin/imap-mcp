package imap

import (
	"context"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
)

type Folder struct {
	Name       string   `json:"name"`
	Delimiter  *string  `json:"delimiter"`
	Selectable bool     `json:"selectable"`
	SpecialUse []string `json:"special_use"`
	Total      *uint32  `json:"total"`
	Unread     *uint32  `json:"unread"`
}

type FolderStatus struct {
	Total  uint32 `json:"total"`
	Unread uint32 `json:"unread"`
}

func validFolder(folder string) bool {
	return folder != "" && !strings.ContainsAny(folder, "\x00\r\n")
}

func (c *Client) GetFolderStatus(ctx context.Context, folder string) (FolderStatus, error) {
	if !validFolder(folder) {
		return FolderStatus{}, ErrInvalidFolder
	}
	// go-imap decodes INBOX in uppercase and matches STATUS replies by exact name.
	if strings.EqualFold(folder, "INBOX") {
		folder = "INBOX"
	}
	var status FolderStatus
	err := c.withConn(ctx, func(client *imapclient.Client, _ imap.CapSet) error {
		data, err := client.Status(folder, &imap.StatusOptions{NumMessages: true, NumUnseen: true}).Wait()
		if err != nil {
			return ErrFolderStatus.wrap(err)
		}
		if data.NumMessages == nil || data.NumUnseen == nil {
			return ErrFolderStatus
		}
		status = FolderStatus{Total: *data.NumMessages, Unread: *data.NumUnseen}
		return nil
	})
	return status, err
}

func (c *Client) ListFolders(ctx context.Context) ([]Folder, error) {
	var folders []Folder
	err := c.withConn(ctx, func(client *imapclient.Client, caps imap.CapSet) error {
		data, err := client.List("", "*", listOptions(caps)).Collect()
		if err != nil {
			return ErrListFolders.wrap(err)
		}
		folders = make([]Folder, len(data))
		for i, item := range data {
			folders[i] = folderFromList(item)
		}
		return nil
	})
	return folders, err
}

func listOptions(caps imap.CapSet) *imap.ListOptions {
	opts := &imap.ListOptions{ReturnSpecialUse: caps.Has(imap.CapSpecialUse)}
	// CapSet.Has implies LIST-STATUS for rev2, but dual-revision servers start in rev1 mode.
	_, advertised := caps[imap.CapListStatus]
	if advertised || (caps.Has(imap.CapIMAP4rev2) && !caps.Has(imap.CapIMAP4rev1)) {
		opts.ReturnStatus = &imap.StatusOptions{NumMessages: true, NumUnseen: true}
	}
	return opts
}

func folderFromList(item *imap.ListData) Folder {
	f := Folder{Name: item.Mailbox, Selectable: true, SpecialUse: []string{}}
	if item.Delim != 0 {
		f.Delimiter = new(string(item.Delim))
	}
	for _, attr := range item.Attrs {
		switch attr {
		case imap.MailboxAttrNoSelect, imap.MailboxAttrNonExistent:
			f.Selectable = false
		case imap.MailboxAttrAll, imap.MailboxAttrArchive, imap.MailboxAttrDrafts,
			imap.MailboxAttrFlagged, imap.MailboxAttrImportant, imap.MailboxAttrJunk,
			imap.MailboxAttrSent, imap.MailboxAttrTrash, imap.MailboxAttrSnoozed,
			imap.MailboxAttrScheduled, imap.MailboxAttrMemos:
			f.SpecialUse = append(f.SpecialUse, strings.TrimPrefix(string(attr), "\\"))
		}
	}
	if item.Status != nil {
		f.Total = item.Status.NumMessages
		f.Unread = item.Status.NumUnseen
	}
	return f
}
