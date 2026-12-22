package syncer

import (
	"testing"

	"klip/internal/model"
)

// A client of an older version uploads the items without their device: what
// this one knows of them stays.
func TestOriginSurvivesAnOlderClient(t *testing.T) {
	local := []model.Item{{ID: "A", SourceDevice: "PC", SourceOS: "windows"}}
	remote := []model.Item{{ID: "a"}, {ID: "b"}, {ID: "c", SourceDevice: "Mac", SourceOS: "darwin"}}
	got := withOrigin(remote, local)
	if got[0].SourceDevice != "PC" || got[0].SourceOS != "windows" || got[1].SourceDevice != "" || got[2].SourceDevice != "Mac" {
		t.Fatalf("%+v", got)
	}
	if remote[0].SourceDevice != "" {
		t.Fatal("the input was changed")
	}
	if Fingerprint(got) != Fingerprint(remote) {
		t.Fatal("the device is part of the fingerprint, which older versions compute without it")
	}
}
