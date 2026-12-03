package skins

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

var faceBounds = image.Rect(0, 0, 8, 8)

func renderFace(raw []byte) ([]byte, error) {
	config, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if config.Width != 64 || (config.Height != 32 && config.Height != 64) {
		return nil, errors.New("unsupported Minecraft skin dimensions")
	}
	skin, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}

	face := image.NewNRGBA(faceBounds)
	draw.Draw(face, faceBounds, skin, image.Pt(8, 8), draw.Src)
	draw.Draw(face, faceBounds, skin, image.Pt(40, 8), draw.Over)
	var output bytes.Buffer
	if err := png.Encode(&output, face); err != nil {
		return nil, err
	}
	return output.Bytes(), nil
}

func fallbackPNG() []byte {
	face := image.NewNRGBA(faceBounds)
	background := image.NewUniform(color.NRGBA{R: 32, G: 63, B: 50, A: 255})
	silhouette := image.NewUniform(color.NRGBA{R: 106, G: 148, B: 122, A: 255})
	draw.Draw(face, faceBounds, background, image.Point{}, draw.Src)
	draw.Draw(face, image.Rect(3, 1, 5, 4), silhouette, image.Point{}, draw.Src)
	draw.Draw(face, image.Rect(2, 5, 6, 7), silhouette, image.Point{}, draw.Src)
	var output bytes.Buffer
	// Encoding this fixed image into a bytes.Buffer cannot fail.
	_ = png.Encode(&output, face)
	return output.Bytes()
}
