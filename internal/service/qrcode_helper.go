package service

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/png"

	"github.com/skip2/go-qrcode"
)

// GenerateQRCodeDataURL 在后端本地生成 PNG 二维码的 Base64 DataURL，避免依赖不稳定外网服务。
func GenerateQRCodeDataURL(content string, size int) (string, error) {
	if size <= 0 {
		size = 256
	}
	qr, err := qrcode.New(content, qrcode.Medium)
	if err != nil {
		return "", fmt.Errorf("create qrcode failed: %w", err)
	}
	img := qr.Image(size)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", fmt.Errorf("encode qrcode png failed: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
