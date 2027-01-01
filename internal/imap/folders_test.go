package imap

import (
	"errors"
	"testing"

	"github.com/emersion/go-imap/v2"
)

func TestGetFolderStatusInvalidName(t *testing.T) {
	client := New(Config{})
	for _, name := range []string{"", "folder\x00", "folder\r", "folder\n"} {
		if _, err := client.GetFolderStatus(t.Context(), name); !errors.Is(err, ErrInvalidFolder) {
			t.Errorf("GetFolderStatus(%q) returned %v, want ErrInvalidFolder", name, err)
		}
	}
}

func TestListOptions(t *testing.T) {
	for _, tt := range []struct {
		name                       string
		caps                       imap.CapSet
		wantStatus, wantSpecialUse bool
	}{
		{"rev1", imap.CapSet{imap.CapIMAP4rev1: {}}, false, false},
		{"rev1 with extensions", imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapListStatus: {}, imap.CapSpecialUse: {}}, true, true},
		{"rev2 only", imap.CapSet{imap.CapIMAP4rev2: {}}, true, false},
		{"dual revision", imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}}, false, false},
		{"dual with LIST-STATUS", imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}, imap.CapListStatus: {}}, true, false},
		{"dual with SPECIAL-USE", imap.CapSet{imap.CapIMAP4rev1: {}, imap.CapIMAP4rev2: {}, imap.CapSpecialUse: {}}, false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := listOptions(tt.caps)
			if (opts.ReturnStatus != nil) != tt.wantStatus {
				t.Errorf("ReturnStatus = %+v, want enabled = %t", opts.ReturnStatus, tt.wantStatus)
			}
			if opts.ReturnSpecialUse != tt.wantSpecialUse {
				t.Errorf("ReturnSpecialUse = %t, want %t", opts.ReturnSpecialUse, tt.wantSpecialUse)
			}
		})
	}
}
