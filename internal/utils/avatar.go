package utils

import (
	"encoding/base64"
	"errors"
	"net/url"
	"path"
	"strings"
	"unicode"
)

const (
	maxAvatarRelativeLen = 512
	maxAvatarRemoteLen   = 2048
	maxAvatarDataURILen  = 10000
)

var allowedAvatarPrefixes = []string{
	"/uploads/avatars/",
	"/uploads/images/",
	"/api/v1/uploads/avatars/",
	"/api/v1/uploads/images/",
}

// ValidateAvatarURL 校验用户头像地址，仅允许：
//   - 空串（清空头像）
//   - 白名单上传路径（/uploads/avatars/、/uploads/images/ 及其 /api/v1 前缀，禁止路径穿越）
//   - 合法 http/https URL
//   - 位图 Data URI（png/jpeg/jpg/gif/webp + base64，拒绝 SVG 与 text/*）
func ValidateAvatarURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || r == '\\' {
			return "", errors.New("头像地址格式无效")
		}
	}
	lower := strings.ToLower(trimmed)
	for _, blocked := range []string{"javascript:", "vbscript:", "file:", "blob:", "data:image/svg", "data:text/"} {
		if strings.HasPrefix(lower, blocked) {
			return "", errors.New("头像地址协议不受支持")
		}
	}
	if strings.HasPrefix(lower, "data:") {
		if len(trimmed) > maxAvatarDataURILen {
			return "", errors.New("头像数据过长")
		}
		commaIdx := strings.IndexByte(trimmed, ',')
		if commaIdx <= 5 {
			return "", errors.New("头像数据格式无效")
		}
		header := strings.ToLower(trimmed[:commaIdx])
		validHeader := false
		for _, allowed := range []string{
			"data:image/png;base64",
			"data:image/jpeg;base64",
			"data:image/jpg;base64",
			"data:image/gif;base64",
			"data:image/webp;base64",
		} {
			if header == allowed {
				validHeader = true
				break
			}
		}
		if !validHeader {
			return "", errors.New("仅支持 PNG/JPEG/GIF/WebP 位图头像")
		}
		payload := trimmed[commaIdx+1:]
		if payload == "" {
			return "", errors.New("头像数据为空")
		}
		if _, err := base64.StdEncoding.DecodeString(payload); err != nil {
			return "", errors.New("头像数据编码无效")
		}
		return trimmed, nil
	}
	if strings.HasPrefix(trimmed, "/") {
		if len(trimmed) > maxAvatarRelativeLen {
			return "", errors.New("头像地址过长")
		}
		if strings.Contains(trimmed, "..") || strings.ContainsAny(trimmed, " \t") {
			return "", errors.New("头像地址格式无效")
		}
		cleanPath := path.Clean(strings.SplitN(trimmed, "?", 2)[0])
		for _, prefix := range allowedAvatarPrefixes {
			if strings.HasPrefix(cleanPath, prefix) && len(cleanPath) > len(prefix) {
				return trimmed, nil
			}
		}
		return "", errors.New("头像路径不在允许范围内")
	}
	if len(trimmed) > maxAvatarRemoteLen || strings.ContainsAny(trimmed, " \t") {
		return "", errors.New("头像地址格式无效")
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", errors.New("头像地址仅支持 HTTP/HTTPS 或系统上传路径")
	}
	return trimmed, nil
}
