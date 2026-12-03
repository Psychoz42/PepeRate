package skins

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strconv"
	"testing"
)

func TestRenderFaceLayers(t *testing.T) {
	for _, height := range []int{32, 64} {
		t.Run(strconv.Itoa(height), func(t *testing.T) {
			face, err := renderFace(testSkin(t, height))
			if err != nil {
				t.Fatal(err)
			}
			decoded, err := png.Decode(bytes.NewReader(face))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := decoded.Bounds(), image.Rect(0, 0, 8, 8); got != want {
				t.Fatalf("face bounds = %v, want %v", got, want)
			}
			pixels := map[image.Point]color.NRGBA{
				{X: 0, Y: 0}: {R: 128, G: 127, A: 255}, // translucent overlay over opaque base
				{X: 1, Y: 0}: {G: 255, A: 255},         // transparent overlay over opaque base
				{X: 2, Y: 0}: {B: 255, A: 128},         // translucent overlay over transparent base
				{X: 3, Y: 0}: {},                       // transparent in both layers
				{X: 4, Y: 0}: {B: 255, A: 128},         // translucent base beneath transparent overlay
				{X: 7, Y: 7}: {R: 255, A: 255},         // opaque overlay over opaque base
			}
			for point, want := range pixels {
				if got := color.NRGBAModel.Convert(decoded.At(point.X, point.Y)).(color.NRGBA); got != want {
					t.Errorf("face pixel %v = %v, want %v", point, got, want)
				}
			}
		})
	}
}

func TestRenderFaceRejectsInvalidPNG(t *testing.T) {
	if _, err := renderFace([]byte("not a PNG")); err == nil {
		t.Error("renderFace accepted non-PNG data")
	}
	if _, err := renderFace(testSkin(t, 96)); err == nil {
		t.Error("renderFace accepted unsupported dimensions")
	}
}

func testSkin(t *testing.T, height int) []byte {
	t.Helper()
	skin := image.NewNRGBA(image.Rect(0, 0, 64, height))
	base := color.NRGBA{G: 255, A: 255}
	glass := color.NRGBA{B: 255, A: 128}
	skin.SetNRGBA(7, 8, color.NRGBA{R: 255, B: 255, A: 255})
	skin.SetNRGBA(8, 8, base)
	skin.SetNRGBA(9, 8, base)
	skin.SetNRGBA(12, 8, glass)
	skin.SetNRGBA(15, 15, base)
	skin.SetNRGBA(40, 8, color.NRGBA{R: 255, A: 128})
	skin.SetNRGBA(42, 8, glass)
	skin.SetNRGBA(47, 15, color.NRGBA{R: 255, A: 255})
	var output bytes.Buffer
	if err := png.Encode(&output, skin); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
