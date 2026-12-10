package clipops

import (
	"strings"
	"testing"
)

func TestSensitivePhone(t *testing.T) {
	hits := []string{"13812345678", "+86 138-1234-5678", "电话 15912345678 联系", "(138) 1234 5678"}
	for _, s := range hits {
		if !ContainsSensitiveInfo(s, SensitiveInfo{Enabled: true, Kinds: []string{"phone"}}) {
			t.Errorf("phone miss: %q", s)
		}
	}
	misses := []string{"12345", "hello world", "1381234567"}
	for _, s := range misses {
		if ContainsSensitiveInfo(s, SensitiveInfo{Enabled: true, Kinds: []string{"phone"}}) {
			t.Errorf("phone false hit: %q", s)
		}
	}
}

func TestSensitiveIDCard(t *testing.T) {
	if !ContainsSensitiveInfo("身份证 11010119900101123X", SensitiveInfo{Enabled: true, Kinds: []string{"idcard"}}) {
		t.Error("idcard miss")
	}
	if ContainsSensitiveInfo("1101011990010112", SensitiveInfo{Enabled: true, Kinds: []string{"idcard"}}) {
		t.Error("idcard false hit (16 digits)")
	}
}

func TestSensitiveEmail(t *testing.T) {
	if !ContainsSensitiveInfo("mail me at a.b+tag@example.co.uk", SensitiveInfo{Enabled: true, Kinds: []string{"email"}}) {
		t.Error("email miss")
	}
	if ContainsSensitiveInfo("not an @email", SensitiveInfo{Enabled: true, Kinds: []string{"email"}}) {
		t.Error("email false hit")
	}
}

func TestSensitiveSecret(t *testing.T) {
	hits := []string{
		"sk-abcdefghijklmnopqrstuvwx",
		"ghp_abcdefghijklmnopqrstuvwx",
		"password=abcdefghijklmnop",
		"api_key: abcdefghijklmnop",
	}
	for _, s := range hits {
		if !ContainsSensitiveInfo(s, SensitiveInfo{Enabled: true, Kinds: []string{"secret"}}) {
			t.Errorf("secret miss: %q", s)
		}
	}
}

func TestSensitivePassword(t *testing.T) {
	if !ContainsSensitiveInfo("Abc123!@#", SensitiveInfo{Enabled: true, Kinds: []string{"password"}}) {
		t.Error("password miss")
	}
	if ContainsSensitiveInfo("abcdefg", SensitiveInfo{Enabled: true, Kinds: []string{"password"}}) {
		t.Error("password false hit (lowercase only)")
	}
	if ContainsSensitiveInfo("Abc12345!@# extra words here", SensitiveInfo{Enabled: true, Kinds: []string{"password"}}) {
		t.Error("password false hit (has spaces)")
	}
}

func TestSensitiveURL(t *testing.T) {
	if !ContainsSensitiveInfo("visit https://secret.internal/admin", SensitiveInfo{Enabled: true, Kinds: []string{"url"}}) {
		t.Error("url miss")
	}
	if !ContainsSensitiveInfo("www.example.com", SensitiveInfo{Enabled: true, Kinds: []string{"url"}}) {
		t.Error("www url miss")
	}
}

func TestSensitiveCustomRule(t *testing.T) {
	if !ContainsSensitiveInfo("code 482913", SensitiveInfo{Enabled: true, CustomRules: []string{`\d{6}`}}) {
		t.Error("custom rule miss")
	}
	// Invalid regex: skipped, no panic.
	if ContainsSensitiveInfo("code 482913", SensitiveInfo{Enabled: true, CustomRules: []string{`[unclosed`}}) {
		t.Error("invalid rule matched")
	}
}

func TestSensitiveSkipsLong(t *testing.T) {
	big := "13812345678 " + strings.Repeat("x", 5000)
	if ContainsSensitiveInfo(big, SensitiveInfo{Enabled: true, Kinds: []string{"phone"}}) {
		t.Error(">5000 chars should skip detection")
	}
	if ContainsSensitiveInfo("data:image/png;base64,13812345678", SensitiveInfo{Enabled: true, Kinds: []string{"phone"}}) {
		t.Error("data: prefix should skip")
	}
}

func TestSensitiveNoKindsMeansNo(t *testing.T) {
	if ContainsSensitiveInfo("13812345678 a@b.co 11010119900101123X", SensitiveInfo{Enabled: true}) {
		t.Error("no kinds → no detection")
	}
	if ContainsSensitiveInfo("13812345678", SensitiveInfo{}) {
		t.Error("disabled → no detection")
	}
}
