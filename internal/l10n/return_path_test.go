package l10n

import "testing"

func TestLanguageSwitchKeepsOnlyAllowedLocalReturnAndCookieEffects(t *testing.T) {
	for _, tc := range []struct{ input, want, classified string }{
		{"/", "/", "/"}, {"/acme/docs", "/acme/docs", "/acme/docs"},
		{"/acme/docs/jobs?cursor=A%2Bb&x=%25&&x=2", "/acme/docs/jobs?cursor=A%2Bb&x=%25&&x=2", "/acme/docs/jobs"},
		{"/acme/docs/views/map?", "/acme/docs/views/map?", "/acme/docs/views/map"},
		{"/unknown/%E6%97%A5", "/unknown/%E6%97%A5", "/unknown/日"},
		{"/%61pi/unknown", "/", "/api/unknown"}, {"/auth/signup", "/", "/auth/signup"},
		{"/settings/language", "/", "/settings/language"},
		{"", "/", ""}, {"https://example.com/", "/", ""}, {"//example.com", "/", ""},
		{"/%2fexample.com", "/", ""}, {"/%5cother.example", "/", ""}, {"/\\other.example", "/", ""},
		{"/acme//docs", "/", ""}, {"/acme%2fdocs", "/", ""},
		{"/foo/../auth/signup", "/", ""}, {"/foo/%2e%2e/auth/signup", "/", ""},
		{"/here#anchor", "/", ""}, {"/here#", "/", ""},
		{"/here?q=%0a", "/", ""}, {"/here?q=%5Cother", "/", ""},
		{"/here?q=%", "/", ""}, {"/here?value=\x7f", "/", ""},
		{"/here?q=two words", "/", ""},
	} {
		t.Run(tc.input, func(t *testing.T) {
			var classified string
			got := ReturnPath(tc.input, func(path string) bool {
				classified = path
				switch path {
				case "/", "/acme/docs", "/acme/docs/jobs", "/acme/docs/views/map", "/unknown/日":
					return true
				default:
					return false
				}
			})
			if got != tc.want || classified != tc.classified {
				t.Fatalf("ReturnPath = %q, classified %q; want %q, %q", got, classified, tc.want, tc.classified)
			}
		})
	}
	if got := ReturnPath("/acme/docs", nil); got != "/" {
		t.Fatalf("ReturnPath without classifier = %q; want /", got)
	}
}
