package k3d

import "testing"

func TestParseDfOutput(t *testing.T) {
	out := "Filesystem           1024-blocks    Used Available Capacity Mounted on\noverlay              345672852  98074428 229966016  30% /\n"
	total, free, err := parseDfOutput(out)
	if err != nil || total != 345672852 || free != 229966016 {
		t.Fatalf("parseDfOutput = %d, %d, %v", total, free, err)
	}
	if _, _, err := parseDfOutput("df: /: No such file"); err == nil {
		t.Fatal("parseDfOutput accepted output without a filesystem line")
	}
}
