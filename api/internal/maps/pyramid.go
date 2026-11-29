package maps

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
)

// A single encoder services the tiles sequentially and reuses its compression workspace.
type encoderBuffer struct{ buffer *png.EncoderBuffer }

func (b *encoderBuffer) Get() *png.EncoderBuffer    { return b.buffer }
func (b *encoderBuffer) Put(buf *png.EncoderBuffer) { b.buffer = buf }

func writePyramid(ctx context.Context, root string, src image.Image, maxZoom int) error {
	encoder := png.Encoder{CompressionLevel: png.BestSpeed, BufferPool: &encoderBuffer{}}
	tile := image.NewNRGBA(image.Rect(0, 0, tileSize, tileSize))
	for zoom := maxZoom; zoom >= 0; zoom-- {
		size := src.Bounds().Dx()
		var next *image.NRGBA
		if zoom > 0 {
			side := (size + 1) / 2
			next = image.NewNRGBA(image.Rect(0, 0, side, side))
		}
		for left := 0; left < size; left += tileSize {
			column := filepath.Join(root, strconv.Itoa(zoom), strconv.Itoa(left/tileSize))
			if err := os.MkdirAll(column, 0755); err != nil {
				return err
			}
			for top := 0; top < size; top += tileSize {
				if err := ctx.Err(); err != nil {
					return err
				}
				w, h := min(tileSize, size-left), min(tileSize, size-top)
				if w != tileSize || h != tileSize {
					clear(tile.Pix)
				}
				draw.Draw(tile, image.Rect(0, 0, w, h), src, image.Pt(left, top), draw.Src)
				path := filepath.Join(column, strconv.Itoa(top/tileSize)+".png")
				if err := encodeTile(path, tile, &encoder); err != nil {
					return fmt.Errorf("write tile %d/%d/%d: %w", zoom, left/tileSize, top/tileSize, err)
				}
				if next != nil {
					reduceTile(next, left/2, top/2, tile, w, h)
				}
			}
		}
		src = next
	}
	return nil
}

func encodeTile(path string, tile *image.NRGBA, encoder *png.Encoder) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := encoder.Encode(file, tile); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

// Average 2x2 pixels in premultiplied alpha. Unused pixels on the east and
// south edges are transparent, including at odd-sized intermediate levels.
func reduceTile(dst *image.NRGBA, left, top int, tile *image.NRGBA, w, h int) {
	for y := 0; y < h; y += 2 {
		for x := 0; x < w; x += 2 {
			i := tile.PixOffset(x, y)
			var red, green, blue, alpha int
			for _, offset := range [...]int{0, 4, tile.Stride, tile.Stride + 4} {
				p := tile.Pix[i+offset : i+offset+4]
				a := int(p[3])
				red += int(p[0]) * a
				green += int(p[1]) * a
				blue += int(p[2]) * a
				alpha += a
			}
			if alpha == 0 {
				continue
			}
			j := dst.PixOffset(left+x/2, top+y/2)
			p := dst.Pix[j : j+4]
			p[0] = uint8((red + alpha/2) / alpha)
			p[1] = uint8((green + alpha/2) / alpha)
			p[2] = uint8((blue + alpha/2) / alpha)
			p[3] = uint8((alpha + 2) / 4)
		}
	}
}
