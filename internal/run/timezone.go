package run

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.majorcontext.com/moat/internal/image"
	"go.majorcontext.com/moat/internal/log"
)

// zoneNamePattern matches an IANA time zone name such as "UTC",
// "America/Los_Angeles" or "America/Argentina/Buenos_Aires". It rejects
// anything that could escape /usr/share/zoneinfo in the container.
var zoneNamePattern = regexp.MustCompile(`^[A-Za-z0-9_+-]+(/[A-Za-z0-9_+-]+)*$`)

// zoneinfoDirPattern finds the zoneinfo directory in a resolved
// /etc/localtime path: /usr/share/zoneinfo/ on Linux,
// /var/db/timezone/zoneinfo/ on macOS, and versioned directories such as
// zoneinfo.default/.
var zoneinfoDirPattern = regexp.MustCompile(`/zoneinfo(?:\.[^/]*)?/`)

// hostTimezoneEnv returns a "TZ=<zone>" entry naming the host's time zone,
// so containers report local time instead of UTC. It returns nil when the
// host zone cannot be determined.
func hostTimezoneEnv() []string {
	localtime, err := filepath.EvalSymlinks("/etc/localtime")
	if err != nil {
		localtime = ""
	}
	etcTimezone, err := os.ReadFile("/etc/timezone")
	if err != nil {
		etcTimezone = nil
	}
	zone := detectHostTimezone(os.Getenv("TZ"), localtime, string(etcTimezone))
	if zone == "" {
		log.Debug("host time zone not detected; container uses its default (UTC)")
		return nil
	}
	return []string{"TZ=" + zone}
}

// detectHostTimezone works out the host's IANA time zone name from, in
// order: the TZ environment variable, the resolved target of /etc/localtime,
// and the contents of /etc/timezone (Debian-based hosts that copy the zone
// file instead of linking it). It returns "" when none gives a valid name.
//
// A TZ value that is a POSIX rule string such as "PST8PDT,M3.2.0,M11.1.0" is
// passed through: libc in the container reads it without zone files.
func detectHostTimezone(tzEnv, localtimeTarget, etcTimezone string) string {
	if tz := strings.TrimSpace(tzEnv); tz != "" {
		tz = strings.TrimPrefix(tz, ":")
		if !strings.HasPrefix(tz, "/") {
			if isPOSIXRule(tz) || zoneNamePattern.MatchString(tz) {
				return tz
			}
			return ""
		}
		// TZ names a zone file on the host; that path means nothing in the
		// container, so take the zone name from it.
		return zoneFromPath(tz)
	}
	if zone := zoneFromPath(localtimeTarget); zone != "" {
		return zone
	}
	if zone := strings.TrimSpace(etcTimezone); zoneNamePattern.MatchString(zone) {
		return zone
	}
	return ""
}

// zoneFromPath extracts the zone name from a zone file path such as
// /usr/share/zoneinfo/Europe/London, dropping the posix/ and right/
// subdirectories that some systems link into.
func zoneFromPath(path string) string {
	loc := zoneinfoDirPattern.FindAllStringIndex(path, -1)
	if len(loc) == 0 {
		return ""
	}
	zone := path[loc[len(loc)-1][1]:]
	zone = strings.TrimPrefix(zone, "posix/")
	zone = strings.TrimPrefix(zone, "right/")
	if !zoneNamePattern.MatchString(zone) {
		return ""
	}
	return zone
}

// posixRulePattern matches a POSIX TZ rule string: a zone abbreviation
// (three or more letters, or a quoted <...> form) followed by a UTC offset and
// optional DST rules, e.g. "EST5EDT", "<+0330>-3:30" or
// "PST8PDT,M3.2.0/2,M11.1.0/2".
var posixRulePattern = regexp.MustCompile(`^(?:[A-Za-z]{3,}|<[A-Za-z0-9+-]+>)[+-]?[0-9][0-9A-Za-z<>+,.:/-]*$`)

// isPOSIXRule reports whether tz is a POSIX TZ rule string rather than a
// zone name. Names without an offset ("UTC", "Europe/Paris") are not.
func isPOSIXRule(tz string) bool {
	return posixRulePattern.MatchString(tz)
}

// hostZoneDirs are where hosts keep zone files: Linux, then macOS.
var hostZoneDirs = []string{"/usr/share/zoneinfo", "/var/db/timezone/zoneinfo"}

// hostTimezoneRule returns the POSIX TZ rule equivalent to the zone named in
// tzEntry ("TZ=<zone>"), read from the host's zone file, or "" if there is
// none. It is for images without zone files, where libc understands a rule
// like "PST8PDT,M3.2.0,M11.1.0" but not "America/Los_Angeles". A tzEntry that
// already holds a rule is returned as is.
func hostTimezoneRule(tzEntry string) string {
	zone := strings.TrimPrefix(tzEntry, "TZ=")
	if isPOSIXRule(zone) {
		return zone
	}
	if !zoneNamePattern.MatchString(zone) {
		return ""
	}
	for _, dir := range hostZoneDirs {
		data, err := os.ReadFile(filepath.Join(dir, zone))
		if err == nil {
			return tzifFooterRule(data)
		}
	}
	return ""
}

// tzifFooterRule returns the POSIX TZ rule stored in the footer of a TZif
// version 2+ zone file ("\n<rule>\n" at the end), or "" if there is none.
// The rule describes the zone's current offsets and DST transitions.
func tzifFooterRule(data []byte) string {
	if len(data) < 5 || string(data[:4]) != "TZif" || data[4] < '2' {
		return ""
	}
	if !bytes.HasSuffix(data, []byte("\n")) {
		return ""
	}
	body := data[:len(data)-1]
	i := bytes.LastIndexByte(body, '\n')
	if i < 0 {
		return ""
	}
	rule := string(body[i+1:])
	if !isPOSIXRule(rule) {
		return ""
	}
	return rule
}

// timezoneEnvForImage adjusts the host TZ entry at env[tzIndex] for the image
// the run uses. The unbuilt default image ships no zone files, so libc there
// ignores a zone name and falls back to UTC with a garbled abbreviation; the
// entry becomes the zone's POSIX rule from ruleFor, or is removed when there
// is no rule. Other images keep the zone name. A tzIndex of -1 means no host
// entry was added. Later TZ entries (profile, moat.yaml, -e) are untouched.
func timezoneEnvForImage(env []string, tzIndex int, img string, ruleFor func(string) string) []string {
	if tzIndex < 0 || tzIndex >= len(env) || img != image.DefaultImage {
		return env
	}
	if rule := ruleFor(env[tzIndex]); rule != "" {
		env[tzIndex] = "TZ=" + rule
		return env
	}
	return append(env[:tzIndex], env[tzIndex+1:]...)
}
