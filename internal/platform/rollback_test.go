package platform

import (
	"strings"
	"testing"
	"time"
)

func TestKeepingTheDataWarnsThatAnOlderVersionMayNotReadIt(t *testing.T) {
	d := KeepData(true)
	if d.ID != "" || !d.Chosen || KeepData(false).Chosen || len(d.Warnings) != 1 || !strings.Contains(d.Warnings[0], "may not be able to read") {
		t.Errorf("%+v", d)
	}
}

func TestOlderDataSaysWhatIsLost(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	both, alone := OldData("b1", "Backup", at, false), OldData("b1", "Backup", at, true)
	if both.ID != "b1" || both.Name != "Backup" || !both.At.Equal(at) || both.Chosen {
		t.Errorf("%+v", both)
	}
	for _, d := range []DataCopy{both, alone} {
		if !strings.Contains(d.Warnings[0], "Everything saved after that is lost.") {
			t.Errorf("warnings = %v", d.Warnings)
		}
	}
	if !strings.Contains(both.Warnings[0], "version and settings go back too") || strings.Contains(alone.Warnings[0], "version and settings") {
		t.Errorf("%q, %q", both.Warnings, alone.Warnings)
	}
}
