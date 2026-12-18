package install

import (
	"os"
	"strings"
)

// zoneTab is where tzdata lists the country (or countries) of each zone.
var zoneTab = "/usr/share/zoneinfo/zone1970.tab"

// CountryForZone returns the ISO 3166 country code of an IANA time zone, read
// from tzdata's zone1970.tab text. A zone shared by several countries gets the
// first one. It returns "" for zones without a country (UTC, Etc/...).
func CountryForZone(tab, zone string) string {
	for _, line := range strings.Split(tab, "\n") {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) >= 3 && f[2] == zone {
			cc, _, _ := strings.Cut(f[0], ",")
			return cc
		}
	}
	return ""
}

// MirrorCountry returns the country code for a zone using the system tzdata.
func MirrorCountry(zone string) string {
	b, err := os.ReadFile(zoneTab)
	if err != nil {
		return ""
	}
	return CountryForZone(string(b), zone)
}
