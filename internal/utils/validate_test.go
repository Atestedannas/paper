package utils

import "testing"

func TestIsValidEmail(t *testing.T) {
	valid := []string{
		"2673078804@qq.com",
		"support@163.com",
		"service.team+vip@gmail.com",
		"contact@outlook.com",
		"dean@tsinghua.edu.cn",
		"hello@liyian.top",
		"  user_01@sub.company-mail.org  ",
	}
	for _, email := range valid {
		if !IsValidEmail(email) {
			t.Fatalf("expected valid email %q to pass", email)
		}
	}

	invalid := []string{
		"",
		"   ",
		"plainaddress",
		"missing-at.com",
		"user@.com",
		"user@domain",
		"user@domain..com",
		"user..name@domain.com",
		"Name <user@domain.com>",
		"user name@domain.com",
		"user@domain.123",
	}
	for _, email := range invalid {
		if IsValidEmail(email) {
			t.Fatalf("expected invalid email %q to fail", email)
		}
	}
}

func TestIsValidContactPhone(t *testing.T) {
	valid := []string{
		"13452623279",
		"023-65432100",
		"400-800-1234",
		"+86 13800138000",
	}
	for _, phone := range valid {
		if !IsValidContactPhone(phone) {
			t.Fatalf("expected valid phone %q to pass", phone)
		}
	}

	invalid := []string{
		"",
		"12345",
		"abc1234567",
		"-------",
	}
	for _, phone := range invalid {
		if IsValidContactPhone(phone) {
			t.Fatalf("expected invalid phone %q to fail", phone)
		}
	}
}
