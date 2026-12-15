package units

import "testing"

func TestBytes(t *testing.T) {
	cases := map[uint64]string{
		0:                          "0 B",
		999:                        "999 B",
		1000:                       "1 KB",
		1_500:                      "1,5 KB",
		500_107_862_016:            "500 GB",
		1_800_000_000_000:          "1,8 TB",
		1_999_999_999_999:          "1,9 TB", // abrunden, nie mehr versprechen
		4_000_787_030_016:          "4 TB",
		16_000_900_661_248:         "16 TB",
		18_446_744_073_709_551_615: "18,4 EB",
	}
	for in, want := range cases {
		if got := Bytes(in); got != want {
			t.Errorf("Bytes(%d) = %q, erwartet %q", in, got, want)
		}
	}
	if got := ApproxBytes(2_000_000_000_000); got != "ca. 2 TB" {
		t.Errorf("ApproxBytes = %q", got)
	}
	if got := Quote("tank"); got != "‚tank‘" {
		t.Errorf("Quote = %q", got)
	}
}
