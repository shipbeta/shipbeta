package parser

import (
	"slices"
	"strings"
	"time"

	"github.com/smallstep/pkcs7"
	"howett.net/plist"
)

type provisioningProfile struct {
	TeamName     string    `plist:"TeamName"`
	Expires      time.Time `plist:"ExpirationDate"`
	AllDevices   bool      `plist:"ProvisionsAllDevices"`
	Devices      []string  `plist:"ProvisionedDevices"`
	Entitlements struct {
		Debug bool `plist:"get-task-allow"`
	} `plist:"Entitlements"`
}

// applyProfile records who may install the build. The signature is not checked:
// the iPhone does that, and we only use this to explain likely failures.
func applyProfile(info *Info, raw []byte) error {
	p7, err := pkcs7.Parse(raw)
	if err != nil {
		return userErr("This IPA's provisioning profile could not be read.")
	}
	var p provisioningProfile
	if _, err := plist.Unmarshal(p7.Content, &p); err != nil {
		return userErr("This IPA's provisioning profile could not be read.")
	}
	info.TeamName = clean(p.TeamName)
	info.ProfileExpires = p.Expires
	switch {
	case p.AllDevices:
		info.Signing = SigningEnterprise
	case len(p.Devices) == 0:
		info.Signing = SigningAppStore
	case p.Entitlements.Debug:
		info.Signing = SigningDevelopment
	default:
		info.Signing = SigningAdHoc
	}
	if info.Signing == SigningAdHoc || info.Signing == SigningDevelopment {
		if len(p.Devices) > maxDevices {
			return userErr("This IPA's provisioning profile lists more devices than Apple allows.")
		}
		for _, id := range p.Devices {
			if id = NormalizeDeviceID(id); id != "" {
				info.DeviceIDs = append(info.DeviceIDs, id)
			}
		}
		slices.Sort(info.DeviceIDs)
		info.DeviceIDs = slices.Compact(info.DeviceIDs)
	}
	return nil
}

// NormalizeDeviceID gives device IDs one spelling, so profiles and enrolled
// phones can be compared.
func NormalizeDeviceID(id string) string { return strings.ToUpper(strings.TrimSpace(id)) }
