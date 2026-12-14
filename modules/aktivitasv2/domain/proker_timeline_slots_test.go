package domain

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse("2006-01-02", s)
	if err != nil {
		t.Fatalf("parse date %s: %v", s, err)
	}
	return d
}

func TestComputeSlotsFromDateRange(t *testing.T) {
	tests := []struct {
		name       string
		start, end string
		want       string
	}{
		{
			name:  "Feb M2 only (Monev Layanan Akademik unit 109)",
			start: "2027-02-08",
			end:   "2027-02-14",
			want:  `["FEBRUARI_M2"]`,
		},
		{
			name:  "Feb single day M4 (Wisuda unit 109)",
			start: "2027-02-24",
			end:   "2027-02-24",
			want:  `["FEBRUARI_M4"]`,
		},
		{
			name:  "Jul M2 and M3",
			start: "2027-07-12",
			end:   "2027-07-18",
			want:  `["JULI_M2","JULI_M3"]`,
		},
		{
			name:  "May 1 does not overflow into APRIL_M4",
			start: "2027-05-01",
			end:   "2027-05-31",
			want:  `["MEI_M1","MEI_M2","MEI_M3","MEI_M4"]`,
		},
		{
			name:  "March 1 does not overflow into FEBRUARI_M4",
			start: "2027-03-01",
			end:   "2027-03-07",
			want:  `["MARET_M1"]`,
		},
		{
			name:  "Leap year Feb 29 2028",
			start: "2028-02-29",
			end:   "2028-02-29",
			want:  `["FEBRUARI_M4"]`,
		},
		{
			name:  "Jan through Feb includes all FEBRUARI slots",
			start: "2027-01-01",
			end:   "2027-02-28",
			want:  `["JANUARI_M1","JANUARI_M2","JANUARI_M3","JANUARI_M4","FEBRUARI_M1","FEBRUARI_M2","FEBRUARI_M3","FEBRUARI_M4"]`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeSlotsFromDateRange(mustDate(t, tc.start), mustDate(t, tc.end))
			if got != tc.want {
				t.Fatalf("ComputeSlotsFromDateRange(%s, %s) = %s, want %s", tc.start, tc.end, got, tc.want)
			}
		})
	}
}

func TestTimelineAutoFillsEmptyJadwalRk(t *testing.T) {
	act := &AktivitasV2{ID: 895, Aktivitas: "Monev", PIC: "Dr. Prihastuti"}

	// Create with "[]" auto-derives FEBRUARI_M2
	res := NewProkerTimelineV3(
		act, uuid.New(), 1, "Monev Ganjil", "Dr. Prihastuti", "RK", 0,
		mustDate(t, "2027-02-08"), mustDate(t, "2027-02-14"), nil, nil,
		"[]", "", "", "", "", "Belum Terlaksana", "",
	)
	if !res.IsSuccess {
		t.Fatalf("NewProkerTimelineV3 failed: %v", res.Error)
	}
	if res.Value.JadwalRk != `["FEBRUARI_M2"]` {
		t.Fatalf("JadwalRk = %s, want [\"FEBRUARI_M2\"]", res.Value.JadwalRk)
	}

	// Update existing broken "[]" row heals automatically
	res.Value.JadwalRk = "[]"
	uRes := UpdateProkerTimelineV3(
		res.Value, act, nil, "", "", "", 0,
		nil, nil, nil, nil,
		"[]", "", "", "", "", "", "",
	)
	if !uRes.IsSuccess {
		t.Fatalf("UpdateProkerTimelineV3 failed: %v", uRes.Error)
	}
	if uRes.Value.JadwalRk != `["FEBRUARI_M2"]` {
		t.Fatalf("healed JadwalRk = %s, want [\"FEBRUARI_M2\"]", uRes.Value.JadwalRk)
	}
}
