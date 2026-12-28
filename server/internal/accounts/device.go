package accounts

import (
	"regexp"
	"strings"
)

// describeDevice turns a raw User-Agent into something a person recognises in their list of devices.
// Muhasabah apps send "Muhasabah/1.0 (iPhone; iOS 18)", shown as "iPhone · iOS 18". Browsers are shown
// as "Chrome on Windows", anything else as "Unknown device".

var ownApp = regexp.MustCompile(`^Muhasabah/(\S+)\s*\(([^;()]{1,60});\s*([^()]{1,60})\)`)

type label struct {
	shape *regexp.Regexp
	name  string
}

var systems = []label{
	{regexp.MustCompile(`iPhone|iPad|iPod`), "iOS"},
	{regexp.MustCompile(`Android`), "Android"},
	{regexp.MustCompile(`Windows`), "Windows"},
	{regexp.MustCompile(`Mac OS X|Macintosh`), "macOS"},
	{regexp.MustCompile(`CrOS`), "ChromeOS"},
	{regexp.MustCompile(`Linux|X11`), "Linux"},
}

// The order matters: Edge and Opera also say "Chrome", and Chrome also says "Safari".
var browsers = []label{
	{regexp.MustCompile(`Edg(e|A|iOS)?/`), "Edge"},
	{regexp.MustCompile(`OPR/|Opera`), "Opera"},
	{regexp.MustCompile(`SamsungBrowser/`), "Samsung Internet"},
	{regexp.MustCompile(`Firefox/|FxiOS/`), "Firefox"},
	{regexp.MustCompile(`Chrome/|CriOS/`), "Chrome"},
	{regexp.MustCompile(`(?s)Safari/.*Version/|Version/.*Safari/`), "Safari"},
}

func first(labels []label, text string) string {
	for _, l := range labels {
		if l.shape.MatchString(text) {
			return l.name
		}
	}
	return ""
}

func describeDevice(userAgent *string) (name string, appVersion *string) {
	if userAgent == nil {
		return "Unknown device", nil
	}
	if m := ownApp.FindStringSubmatch(*userAgent); m != nil {
		return strings.Join(strings.Fields(m[2]), " ") + " · " + strings.Join(strings.Fields(m[3]), " "), &m[1]
	}
	browser, system := first(browsers, *userAgent), first(systems, *userAgent)
	switch {
	case browser != "" && system != "":
		return browser + " on " + system, nil
	case browser != "":
		return browser, nil
	}
	return "Unknown device", nil
}

// DeviceKind says what kind of device it is for somebody who decides whether to let it in. A device can write anything in
// its User-Agent, also "your own phone". So this only gives words from the lists above.
func (s *Service) DeviceKind(userAgent string) string {
	system := first(systems, userAgent)
	if ownApp.MatchString(userAgent) {
		switch system {
		case "iOS":
			return "iPhone or iPad"
		case "Android":
			return "Android phone or tablet"
		}
		return "Unknown device"
	}
	if browser := first(browsers, userAgent); browser != "" && system != "" {
		return browser + " on " + system
	}
	return "Unknown device"
}
