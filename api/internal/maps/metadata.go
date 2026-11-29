package maps

import (
	"fmt"
	"math/bits"
)

const tileSize = 256

type Bounds struct {
	MinX int64 `json:"minX"`
	MinZ int64 `json:"minZ"`
	MaxX int64 `json:"maxX"`
	MaxZ int64 `json:"maxZ"`
}

type Metadata struct {
	Version  string `json:"version"`
	Size     int    `json:"size"`
	OriginX  int    `json:"originX"`
	OriginZ  int    `json:"originZ"`
	Bounds   Bounds `json:"bounds"`
	TileSize int    `json:"tileSize"`
	MinZoom  int    `json:"minZoom"`
	MaxZoom  int    `json:"maxZoom"`
	TileURL  string `json:"tileUrl"`
}

func NewMetadata(world, version string, size, originX, originZ int) Metadata {
	west, north := -int64(originX), -int64(originZ)
	return Metadata{
		Version: version, Size: size, OriginX: originX, OriginZ: originZ,
		Bounds:   Bounds{west, north, west + int64(size), north + int64(size)},
		TileSize: tileSize, MaxZoom: bits.Len(uint((size - 1) / tileSize)),
		TileURL: fmt.Sprintf("/public/maps/%s/%s/{z}/{x}/{y}.png", world, version),
	}
}
