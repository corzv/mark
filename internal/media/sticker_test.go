package media

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestStickerToPNG needs ffmpeg (to make test stickers) and python with Pillow.
func TestStickerToPNG(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if exec.Command("python", "-c", "import PIL").Run() != nil {
		t.Skip("python with Pillow not available")
	}
	dir := t.TempDir()
	static := filepath.Join(dir, "static.webp")
	anim := filepath.Join(dir, "anim.webp")
	mk := func(args ...string) {
		if out, err := exec.Command("ffmpeg", append([]string{"-y", "-loglevel", "error"}, args...)...).CombinedOutput(); err != nil {
			t.Skipf("ffmpeg can't encode webp: %v %s", err, out)
		}
	}
	mk("-f", "lavfi", "-i", "color=c=orange:s=128x128", "-frames:v", "1", "-c:v", "libwebp", static)
	mk("-f", "lavfi", "-i", "testsrc=size=128x128:rate=10:duration=1", "-c:v", "libwebp", "-loop", "0", anim)

	ctx := context.Background()
	out, animated, err := StickerToPNG(ctx, "", static)
	if err != nil || animated || filepath.Ext(out) != ".png" {
		t.Fatalf("static: %s %v %v", out, animated, err)
	}
	out, animated, err = StickerToPNG(ctx, "", anim)
	if err != nil || !animated {
		t.Fatalf("animated: %s %v %v", out, animated, err)
	}
	if st, err := os.Stat(out); err != nil || st.Size() == 0 {
		t.Fatal("no contact sheet written")
	}
}
