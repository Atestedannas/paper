package utils

import (
	"image"
	"image/color"
	"testing"
)

func TestResizeImageInterpolatesPixels(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 2, 1))
	source.Set(0, 0, color.Black)
	source.Set(1, 0, color.White)
	resized := resizeImage(source, 3, 1)
	red, _, _, _ := resized.At(1, 0).RGBA()
	if red < 30000 || red > 35535 {
		t.Fatalf("middle pixel red = %d, want interpolated gray", red)
	}
}
