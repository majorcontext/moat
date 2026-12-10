package run

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.majorcontext.com/moat/internal/image"
)

func TestDetectHostTimezone(t *testing.T) {
	tests := []struct {
		name        string
		tzEnv       string
		localtime   string
		etcTimezone string
		want        string
	}{
		{
			name:      "macOS localtime link",
			localtime: "/var/db/timezone/zoneinfo/America/Los_Angeles",
			want:      "America/Los_Angeles",
		},
		{
			name:      "Linux localtime link",
			localtime: "/usr/share/zoneinfo/Europe/London",
			want:      "Europe/London",
		},
		{
			name:      "three-level zone name",
			localtime: "/usr/share/zoneinfo/America/Argentina/Buenos_Aires",
			want:      "America/Argentina/Buenos_Aires",
		},
		{
			name:      "versioned zoneinfo directory",
			localtime: "/usr/share/zoneinfo.default/Asia/Tokyo",
			want:      "Asia/Tokyo",
		},
		{
			name:      "posix subdirectory dropped",
			localtime: "/usr/share/zoneinfo/posix/Australia/Sydney",
			want:      "Australia/Sydney",
		},
		{
			name:      "right subdirectory dropped",
			localtime: "/usr/share/zoneinfo/right/UTC",
			want:      "UTC",
		},
		{
			name:        "copied localtime falls back to /etc/timezone",
			localtime:   "/etc/localtime",
			etcTimezone: "Europe/Berlin\n",
			want:        "Europe/Berlin",
		},
		{
			name:        "localtime link wins over /etc/timezone",
			localtime:   "/usr/share/zoneinfo/Europe/Paris",
			etcTimezone: "Europe/Berlin\n",
			want:        "Europe/Paris",
		},
		{
			name:      "TZ zone name wins over localtime",
			tzEnv:     "Asia/Kolkata",
			localtime: "/usr/share/zoneinfo/Europe/Paris",
			want:      "Asia/Kolkata",
		},
		{
			name:      "TZ with leading colon",
			tzEnv:     ":UTC",
			localtime: "/usr/share/zoneinfo/Europe/Paris",
			want:      "UTC",
		},
		{
			name:      "TZ as host zone file path",
			tzEnv:     ":/usr/share/zoneinfo/Asia/Tokyo",
			localtime: "/usr/share/zoneinfo/Europe/Paris",
			want:      "Asia/Tokyo",
		},
		{
			name:  "TZ POSIX rule passed through",
			tzEnv: "PST8PDT,M3.2.0/2,M11.1.0/2",
			want:  "PST8PDT,M3.2.0/2,M11.1.0/2",
		},
		{
			name:  "TZ quoted POSIX abbreviation",
			tzEnv: "<+0330>-3:30",
			want:  "<+0330>-3:30",
		},
		{
			name:      "invalid TZ yields nothing rather than another zone",
			tzEnv:     "not a zone",
			localtime: "/usr/share/zoneinfo/Europe/Paris",
			want:      "",
		},
		{
			name:  "TZ path traversal rejected",
			tzEnv: "../../etc/passwd",
			want:  "",
		},
		{
			name:  "TZ path outside zoneinfo rejected",
			tzEnv: "/etc/localtime",
			want:  "",
		},
		{
			name:      "localtime with traversal rejected",
			localtime: "/usr/share/zoneinfo/../../../etc/passwd",
			want:      "",
		},
		{
			name:        "invalid /etc/timezone rejected",
			etcTimezone: "Europe/../../etc\n",
			want:        "",
		},
		{
			name: "nothing detectable",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectHostTimezone(tt.tzEnv, tt.localtime, tt.etcTimezone)
			if got != tt.want {
				t.Errorf("detectHostTimezone(%q, %q, %q) = %q, want %q",
					tt.tzEnv, tt.localtime, tt.etcTimezone, got, tt.want)
			}
		})
	}
}

func TestHostTimezoneEnv(t *testing.T) {
	t.Run("TZ set", func(t *testing.T) {
		t.Setenv("TZ", "Pacific/Auckland")
		got := hostTimezoneEnv()
		if len(got) != 1 || got[0] != "TZ=Pacific/Auckland" {
			t.Errorf("hostTimezoneEnv() = %q, want [TZ=Pacific/Auckland]", got)
		}
	})
	t.Run("TZ invalid", func(t *testing.T) {
		t.Setenv("TZ", "not a zone")
		if got := hostTimezoneEnv(); got != nil {
			t.Errorf("hostTimezoneEnv() = %q, want nil", got)
		}
	})
	t.Run("TZ unset reads the system", func(t *testing.T) {
		t.Setenv("TZ", "")
		got := hostTimezoneEnv()
		// The result depends on the machine; it must be absent or one
		// well-formed entry.
		if len(got) > 1 || (len(got) == 1 && !strings.HasPrefix(got[0], "TZ=")) {
			t.Errorf("hostTimezoneEnv() = %q, want nil or one TZ= entry", got)
		}
	})
}

func TestTzifFooterRule(t *testing.T) {
	// A v2 TZif file ends with "\n<POSIX rule>\n" after its binary data.
	header := "TZif2" + strings.Repeat("\x00", 40)
	tests := []struct {
		name string
		data string
		want string
	}{
		{"v2 footer", header + "\nPST8PDT,M3.2.0,M11.1.0\n", "PST8PDT,M3.2.0,M11.1.0"},
		{"v3 footer with quoted abbreviation", "TZif3" + strings.Repeat("\x00", 40) + "\n<+0530>-5:30\n", "<+0530>-5:30"},
		{"empty footer", header + "\n\n", ""},
		{"v1 file has no footer", "TZif\x00" + strings.Repeat("\x00", 40) + "\nPST8PDT\n", ""},
		{"not a zone file", "hello\nPST8PDT\n", ""},
		{"no trailing newline", header + "\nPST8PDT", ""},
		{"footer is not a rule", header + "\nnot a rule\n", ""},
		{"too short", "TZ", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tzifFooterRule([]byte(tt.data)); got != tt.want {
				t.Errorf("tzifFooterRule() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestHostTimezoneRule(t *testing.T) {
	if got := hostTimezoneRule("TZ=EST5EDT,M3.2.0,M11.1.0"); got != "EST5EDT,M3.2.0,M11.1.0" {
		t.Errorf("rule entry: got %q, want it unchanged", got)
	}
	if got := hostTimezoneRule("TZ=../../etc/passwd"); got != "" {
		t.Errorf("traversal: got %q, want empty", got)
	}
	if got := hostTimezoneRule("TZ=No/Such_Zone"); got != "" {
		t.Errorf("missing zone: got %q, want empty", got)
	}

	// Real zone file, when the host has one: Los Angeles observes DST, so
	// its rule must name both offsets.
	found := false
	for _, dir := range hostZoneDirs {
		if _, err := os.Stat(filepath.Join(dir, "America/Los_Angeles")); err == nil {
			found = true
		}
	}
	if !found {
		t.Skip("no host zone files")
	}
	if got := hostTimezoneRule("TZ=America/Los_Angeles"); !strings.HasPrefix(got, "PST8PDT") {
		t.Errorf("America/Los_Angeles: got %q, want a PST8PDT rule", got)
	}
}

func TestTimezoneEnvForImage(t *testing.T) {
	rule := func(string) string { return "PST8PDT,M3.2.0,M11.1.0" }
	noRule := func(string) string { return "" }
	base := func() []string { return []string{"A=1", "TZ=America/Los_Angeles", "TZ=Europe/Paris"} }

	tests := []struct {
		name    string
		tzIndex int
		img     string
		ruleFor func(string) string
		want    []string
	}{
		{
			name: "default image gets the POSIX rule", tzIndex: 1, img: image.DefaultImage, ruleFor: rule,
			want: []string{"A=1", "TZ=PST8PDT,M3.2.0,M11.1.0", "TZ=Europe/Paris"},
		},
		{
			name: "default image without a rule drops host TZ", tzIndex: 1, img: image.DefaultImage, ruleFor: noRule,
			want: []string{"A=1", "TZ=Europe/Paris"},
		},
		{
			name: "built image keeps the zone name", tzIndex: 1, img: "moat/run:abc123", ruleFor: rule,
			want: base(),
		},
		{
			name: "no host entry leaves env alone", tzIndex: -1, img: image.DefaultImage, ruleFor: rule,
			want: base(),
		},
		{
			name: "out-of-range index leaves env alone", tzIndex: 9, img: image.DefaultImage, ruleFor: rule,
			want: base(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := timezoneEnvForImage(base(), tt.tzIndex, tt.img, tt.ruleFor)
			if strings.Join(got, "|") != strings.Join(tt.want, "|") {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
