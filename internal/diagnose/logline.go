package diagnose

import (
	"regexp"
	"strings"
)

// failurePatterns name real failures. Anything not listed here is treated as
// information, whatever its syslog level: drivers print many harmless "errors",
// and a false alarm is worse than a missed detail.
var failurePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(failed|unable) to (load|request) (\S+ )?(firmware|microcode|ucode)`),
	regexp.MustCompile(`(?i)(failed|unable) to load \S*\.(fw|bin|ucode|sfi)\b`),
	regexp.MustCompile(`(?i)firmware load for \S+ failed`),
	regexp.MustCompile(`(?i)firmware (load|loading|download|initiali[sz]ation) (failed|error|timed? ?out)`),
	regexp.MustCompile(`(?i)(request for firmware .* failed|no suitable firmware|firmware file .* not found)`),
	regexp.MustCompile(`(?i)(probe of \S+|probe with driver \S+|probe) failed|failed to probe`),
	regexp.MustCompile(`(?i)\berror -[1-9]\d*\b`),
	regexp.MustCompile(`(?i)\btimed out\b|\btimeout (waiting|expired|error|while|on)\b|\b(command|transmit) timeout\b`),
	regexp.MustCompile(`(?i)reset (failed|failure)|(failed|unable) to reset|can'?t reset`),
	regexp.MustCompile(`(?i)(failed to initiali[sz]e|initiali[sz]ation failed|can'?t add hid device)`),
	regexp.MustCompile(`(?i)over-?current`),
	regexp.MustCompile(`(?i)(unable to enumerate|not accepting address|cannot enable|can'?t set config|can'?t read config|descriptor read.*error|disabled by hub)`),
	regexp.MustCompile(`(?i)(not responding|controller died|hc died|hardware error|fatal error|\*ERROR\*.*(fail|hang)|GPU HANG)`),
	regexp.MustCompile(`(?i)severity=Uncorrected|AER: (Multiple )?Uncorrected`),
	// USB power and bandwidth shortages, PCI power states, hung NICs.
	regexp.MustCompile(`(?i)rejected \d+ configurations? due to insufficient|not enough bandwidth`),
	regexp.MustCompile(`(?i)(unable to|can'?t) change power state .*inaccessible|detected (hardware|tx) unit hang`),
	regexp.MustCompile(`(?i)^nvme nvme\d+: (I/O .*\btimeout\b|controller is down|device not ready|removing after probe failure)`),
}

// benignPatterns override failurePatterns: -517 is a deferred probe that the
// kernel retries, corrected PCIe errors need no action, and a Wi-Fi access
// point that does not answer says nothing about the adapter.
var benignPatterns = regexp.MustCompile(`(?i)error -517\b|severity=Corrected|AER: (Multiple )?Corrected|\brecovered\b|(authentication|association) with \S+ timed out`)

var (
	firmwareFailure = regexp.MustCompile(`(?i)firmware|microcode|ucode|\.(fw|sfi)\b`)
	firmwareSuccess = regexp.MustCompile(`(?i)loaded firmware|firmware (version \S+ )?(was )?(successfully )?loaded|firmware download (complete|succe)|(GuC|HuC|DMC) firmware .*(version|authenticated)`)
	probeDriver     = regexp.MustCompile(`(?i)probe with driver (\S+) failed|^(\S+?):? \S+: probe (?:of \S+ )?failed`)
)

// IsFailure reports whether one kernel log message describes a real failure.
func IsFailure(msg string) bool {
	if benignPatterns.MatchString(msg) {
		return false
	}
	for _, p := range failurePatterns {
		if p.MatchString(msg) {
			return true
		}
	}
	return false
}

// otherDriverProbe reports a probe failure of a driver that is not the one now
// bound, which means another driver took the device over successfully.
func otherDriverProbe(msg, bound string) bool {
	m := probeDriver.FindStringSubmatch(msg)
	if m == nil || bound == "" {
		return false
	}
	name := m[1] + m[2]
	return !sameModule(strings.TrimSuffix(name, ":"), bound)
}

func sameModule(a, b string) bool {
	return strings.ReplaceAll(a, "-", "_") == strings.ReplaceAll(b, "-", "_")
}
