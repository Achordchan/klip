package syncer

import (
	"testing"
	"time"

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

// Copied again by the older client, the item may come from its device.
func TestOriginOfACopyOnAnOlderClient(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 678, time.UTC)
	local := []model.Item{{ID: "a", CapturedAt: model.Time{Time: at}, SourceDevice: "PC", SourceOS: "windows"}}
	same := model.Item{ID: "a", CapturedAt: model.Time{Time: at.In(time.FixedZone("", 8*3600))}}
	again := model.Item{ID: "a", CapturedAt: model.Time{Time: at.Add(time.Minute)}, CopyCount: 2}
	if got := withOrigin([]model.Item{same}, local)[0]; got.SourceDevice != "PC" {
		t.Errorf("the same copy: %+v", got)
	}
	if got := withOrigin([]model.Item{again}, local)[0]; got.SourceDevice != "" || got.SourceOS != "" {
		t.Errorf("another copy: %+v", got)
	}
}
