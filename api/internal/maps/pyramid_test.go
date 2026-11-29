package maps

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// Cross two seams on each axis and leave an odd, partially covered edge.
func TestAsymmetricPyramid(t *testing.T) {
	const size = 515
	src := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			src.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), uint8(3*x + y), 255})
		}
	}
	// One transparent and three opaque pixels, with distinct colour channels.
	src.SetNRGBA(2, 0, color.NRGBA{})
	src.SetNRGBA(3, 0, color.NRGBA{255, 0, 0, 255})
	src.SetNRGBA(2, 1, color.NRGBA{0, 255, 0, 255})
	src.SetNRGBA(3, 1, color.NRGBA{0, 0, 255, 255})
	meta := NewMetadata("mp1", "test", size, 17, 83)
	if meta.Bounds != (Bounds{-17, -83, 498, 432}) || meta.MaxZoom != 2 {
		t.Fatalf("unexpected geometry: %+v", meta)
	}
	root := t.TempDir()
	if err := writePyramid(context.Background(), root, src, meta.MaxZoom); err != nil {
		t.Fatal(err)
	}
	for zoom := 0; zoom <= 2; zoom++ {
		scale := 1 << (2 - zoom)
		tiles := (size + 256*scale - 1) / (256 * scale)
		for ty := 0; ty < tiles; ty++ {
			for tx := 0; tx < tiles; tx++ {
				path := filepath.Join(root, strconv.Itoa(zoom), strconv.Itoa(tx), strconv.Itoa(ty)+".png")
				tile := readTile(t, path)
				if tile.Bounds() != image.Rect(0, 0, 256, 256) {
					t.Fatal(tile.Bounds())
				}
				for y := 0; y < 256; y++ {
					for x := 0; x < 256; x++ {
						sx, sy := (tx*256+x)*scale, (ty*256+y)*scale
						want := averaged(src, sx, sy, scale)
						got := color.NRGBAModel.Convert(tile.At(x, y)).(color.NRGBA)
						// Coarse levels round each preceding 2x2 reduction to 8 bits.
						tolerance := 0
						if zoom == 0 {
							tolerance = 1
						}
						if !closePixel(got, want, tolerance) {
							t.Fatalf("zoom %d tile %d,%d pixel %d,%d block %d,%d: got %v want %v", zoom, tx, ty, x, y, sx-17, sy-83, got, want)
						}
					}
				}
			}
		}
	}
}

func readTile(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// Compute the expectation directly from the original source rectangle.
func averaged(src *image.NRGBA, sx, sy, scale int) color.NRGBA {
	var red, green, blue, alpha int
	for y := sy; y < min(sy+scale, src.Rect.Max.Y); y++ {
		for x := sx; x < min(sx+scale, src.Rect.Max.X); x++ {
			c := src.NRGBAAt(x, y)
			a := int(c.A)
			red += int(c.R) * a
			green += int(c.G) * a
			blue += int(c.B) * a
			alpha += a
		}
	}
	if alpha == 0 {
		return color.NRGBA{}
	}
	n := scale * scale
	return color.NRGBA{uint8((red + alpha/2) / alpha), uint8((green + alpha/2) / alpha), uint8((blue + alpha/2) / alpha), uint8((alpha + n/2) / n)}
}

func closePixel(a, b color.NRGBA, tolerance int) bool {
	for _, pair := range [][2]uint8{{a.R, b.R}, {a.G, b.G}, {a.B, b.B}, {a.A, b.A}} {
		d := int(pair[0]) - int(pair[1])
		if d < -tolerance || d > tolerance {
			return false
		}
	}
	return true
}
