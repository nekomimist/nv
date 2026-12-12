package textureplan

import "testing"

func TestChoose(t *testing.T) {
	for _, tc := range []struct {
		width, height, limit int
		want                 Mode
	}{
		{120, 160, 0, Atlas},
		{512, 512, 0, Atlas},
		{1024, 1024, 0, Dedicated},
		{3840, 2160, 0, Atlas},
		{4095, 4095, 0, Dedicated},
		{4096, 4096, 0, Dedicated},
		{4097, 4097, 0, Tiled},
		{4097, 4097, 5000, Atlas},
		{4096, 2049, 0, Dedicated},
		{6000, 4000, 0, Atlas},
		{8191, 1023, 0, Dedicated},
		{8192, 1023, 0, Dedicated},
		{8192, 8192, 0, Dedicated},
		{8193, 10, 0, Tiled},
		{4096, 4096, 4095, Tiled},
		{4096, 4096, 4096, Dedicated},
		{1000, 200, 512, Tiled},
	} {
		if got := Choose(tc.width, tc.height, tc.limit, true); got != tc.want || Choose(tc.height, tc.width, tc.limit, true) != tc.want {
			t.Errorf("%dx%d limit %d: got %v, want %v", tc.width, tc.height, tc.limit, got, tc.want)
		}
	}
	if Choose(4097, 4097, 0, false) != Atlas || Choose(2000, 2000, 1200, false) != Tiled {
		t.Fatal("non-Windows threshold changed")
	}
}

func TestTiledAxis(t *testing.T) {
	for n := 1; n <= DefaultLimit; n++ {
		want := 0
		for pos := 0; pos < n; pos += Core {
			edge := 16
			for edge < min(n-pos, Core)+2*Gutter {
				edge *= 2
			}
			want += edge
		}
		if got := tiledAxis(n); got != want {
			t.Fatalf("axis %d: got %d, want %d", n, got, want)
		}
	}
}
