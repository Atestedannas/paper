package utils

import (
	"net/mail"
	"strings"
	"unicode"
)

// IsValidEmail 校验邮箱格式（支持任意合法域名，不限定特定邮箱后缀）。
func IsValidEmail(raw string) bool {
	email := strings.TrimSpace(raw)
	if email == "" || len(email) > 254 {
		return false
	}
	if strings.ContainsAny(email, " \t\r\n") {
		return false
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || !strings.EqualFold(addr.Address, email) {
		return false
	}
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 {
		return false
	}
	local := email[:at]
	domain := email[at+1:]
	if len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	dot := strings.LastIndexByte(domain, '.')
	if dot <= 0 || dot >= len(domain)-2 {
		return false
	}
	tld := domain[dot+1:]
	for _, r := range tld {
		if !unicode.IsLetter(r) {
			return false
		}
	}
	return true
}

// IsValidContactPhone 校验客服联系电话（支持手机号、区号座机及 400/800 热线）。
func IsValidContactPhone(raw string) bool {
	phone := strings.TrimSpace(raw)
	if len(phone) < 7 || len(phone) > 20 {
		return false
	}
	digits := 0
	for _, r := range phone {
		switch {
		case r >= '0' && r <= '9':
			digits++
		case r == '-' || r == ' ' || r == '+' || r == '(' || r == ')':
		default:
			return false
		}
	}
	return digits >= 7
}
