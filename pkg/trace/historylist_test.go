package trace

import (
	"testing"
	"time"
)

func TestDecodeHistoryList(t *testing.T) {
	entries, err := DecodeHistoryList(readFixture(t, "historyls/mstage-fail-dc.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4", len(entries))
	}
	first := entries[0]
	if first.Builder != "cb-dc" || first.Node != "cb-dc0" || first.ID != "75f4tzpk25gkld753mtshpvbq" ||
		first.Ref != "cb-dc/cb-dc0/75f4tzpk25gkld753mtshpvbq" {
		t.Errorf("first ref = %q (%q %q %q)", first.Ref, first.Builder, first.Node, first.ID)
	}
	if first.Name != "fail" || first.Status != "Error" {
		t.Errorf("first name/status = %q/%q", first.Name, first.Status)
	}
	if first.TotalSteps != 9 || first.CompletedSteps != 8 || first.CachedSteps != 2 {
		t.Errorf("first steps = %d/%d/%d", first.TotalSteps, first.CompletedSteps, first.CachedSteps)
	}
	if first.CompletedAt == nil || !first.CompletedAt.After(first.CreatedAt) {
		t.Errorf("first created/completed = %v/%v", first.CreatedAt, first.CompletedAt)
	}
	last := entries[3]
	if last.Name != "mstage" || last.Status != "Completed" || last.CachedSteps != 0 || last.TotalSteps != 14 {
		t.Errorf("last = %q %q %d/%d", last.Name, last.Status, last.CachedSteps, last.TotalSteps)
	}
	for i := 1; i < len(entries); i++ {
		if entries[i].CreatedAt.After(entries[i-1].CreatedAt) {
			t.Errorf("entry %d is newer than entry %d; buildx lists the newest first", i, i-1)
		}
	}
}

func TestDecodeHistoryListRunningAndBlank(t *testing.T) {
	in := "\n" + `{"ref":"b/b0/x","name":"n","status":"Running","created_at":"2026-12-09T12:00:00Z","total_steps":3}` + "\n\n"
	entries, err := DecodeHistoryList([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].CompletedAt != nil || entries[0].Status != "Running" {
		t.Fatalf("entries = %+v", entries)
	}
	if want := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC); !entries[0].CreatedAt.Equal(want) {
		t.Errorf("CreatedAt = %v", entries[0].CreatedAt)
	}
	if entries, err := DecodeHistoryList(nil); err != nil || len(entries) != 0 {
		t.Errorf("empty list = %v, %v", entries, err)
	}
}

func TestDecodeHistoryListErrors(t *testing.T) {
	for _, in := range []string{`{"ref":`, `{"name":"x"}`, `{"ref":"only-id"}`, `[1]`} {
		if _, err := DecodeHistoryList([]byte(in)); err == nil {
			t.Errorf("DecodeHistoryList(%q) = nil error", in)
		}
	}
}
