// Package media prepares WhatsApp media for Claude.
package media

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// stickerScript converts a WebP sticker to PNG with Pillow. Animated stickers become
// a strip of up to 6 evenly spaced frames, so the motion (often the joke) survives.
const stickerScript = `
import sys
from PIL import Image
src, dst = sys.argv[1], sys.argv[2]
im = Image.open(src)
n = getattr(im, "n_frames", 1)
if n <= 1:
    im.convert("RGBA").save(dst)
    print("static")
    sys.exit(0)
k = min(6, n)
idx = [round(i * (n - 1) / max(k - 1, 1)) for i in range(k)]
frames = []
for i in idx:
    im.seek(i)
    f = im.convert("RGBA")
    f.thumbnail((256, 256))
    frames.append(f)
cols = 3 if k > 3 else k
rows = (k + cols - 1) // cols
w, h = 256, 256
sheet = Image.new("RGBA", (cols * w, rows * h), (255, 255, 255, 255))
for j, f in enumerate(frames):
    x, y = (j % cols) * w, (j // cols) * h
    sheet.paste(f, (x + (w - f.width) // 2, y + (h - f.height) // 2), f)
sheet.save(dst)
print("animated", k)
`

// StickerToPNG converts a sticker for Claude and returns the new path and whether it
// was animated. On any failure it returns the original path, which Claude can still
// read when the sticker is static.
func StickerToPNG(ctx context.Context, python, path string) (out string, animated bool, err error) {
	if python == "" {
		python = "python"
	}
	dst := strings.TrimSuffix(path, ".webp") + ".png"
	cmd := exec.CommandContext(ctx, python, "-c", stickerScript, path, dst)
	hide(cmd)
	res, err := cmd.CombinedOutput()
	if err != nil {
		return path, false, fmt.Errorf("sticker conversion: %v: %s", err, strings.TrimSpace(string(res)))
	}
	return dst, strings.HasPrefix(strings.TrimSpace(string(res)), "animated"), nil
}
