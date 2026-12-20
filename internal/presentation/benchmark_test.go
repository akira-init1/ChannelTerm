package presentation

import (
	"io"
	"strings"
	"testing"
)

// BenchmarkHighlight compares complete records and short serial reads at equal input volume.
func BenchmarkHighlight(b *testing.B) {
	const boot = "[    0.012345] mmcblk0boot1: mmc0:0001 4.00 MiB ready\n"
	for _, tc := range []struct {
		name, line string
		step       int
	}{
		{"Plain", "initializing peripherals on the target board\n", 0},
		{"Boot", boot, 0},
		{"Boot4", boot, 4},
		{"Dense", strings.Repeat("0x80000000 ", 32) + "\n", 0},
		{"Ifconfig", "          inet addr:192.0.2.194  Bcast:192.0.2.255  Mask:255.255.255.0\r\n", 4},
	} {
		b.Run(tc.name, func(b *testing.B) {
			r := New(io.Discard)
			p := []byte(tc.line)
			step := tc.step
			if step == 0 {
				step = len(p)
			}
			b.SetBytes(int64(len(p)))
			b.ReportAllocs()
			for b.Loop() {
				for j := 0; j < len(p); j += step {
					if _, err := r.Write(p[j:min(j+step, len(p))]); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
