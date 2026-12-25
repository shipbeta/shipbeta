package parser

import (
	"path"
	"slices"
	"strings"

	"howett.net/plist"
)

// findAppDir returns "Payload/<Name>.app/" for an IPA, or "".
func findAppDir(a *archive) string {
	var found []string
	for name := range a.files {
		parts := strings.Split(name, "/")
		if len(parts) == 3 && parts[0] == "Payload" && strings.HasSuffix(parts[1], ".app") && parts[2] == "Info.plist" {
			found = append(found, "Payload/"+parts[1]+"/")
		}
	}
	if len(found) == 0 {
		return ""
	}
	return slices.Min(found)
}

type iconSet struct {
	Primary struct {
		Files []string `plist:"CFBundleIconFiles"`
		Name  string   `plist:"CFBundleIconName"`
	} `plist:"CFBundlePrimaryIcon"`
}

type infoPlist struct {
	BundleID    string   `plist:"CFBundleIdentifier"`
	DisplayName string   `plist:"CFBundleDisplayName"`
	Name        string   `plist:"CFBundleName"`
	Version     string   `plist:"CFBundleShortVersionString"`
	Build       string   `plist:"CFBundleVersion"`
	MinOS       string   `plist:"MinimumOSVersion"`
	Platforms   []string `plist:"CFBundleSupportedPlatforms"`
	Icons       iconSet  `plist:"CFBundleIcons"`
	IconsPad    iconSet  `plist:"CFBundleIcons~ipad"`
	LegacyIcons []string `plist:"CFBundleIconFiles"`
	LegacyIcon  string   `plist:"CFBundleIconFile"`
}

func parseIPA(a *archive, dir string) (Info, error) {
	raw, err := a.read(dir + "Info.plist")
	if err != nil {
		return Info{}, err
	}
	var p infoPlist
	if _, err := plist.Unmarshal(raw, &p); err != nil {
		return Info{}, userErr("This IPA's Info.plist could not be read.")
	}
	if clean(p.BundleID) == "" {
		return Info{}, userErr("This IPA has no bundle identifier.")
	}
	if slices.Contains(p.Platforms, "iPhoneSimulator") {
		return Info{}, userErr("This build was made for the iOS Simulator and can't be installed on an iPhone. Archive it for a real device instead.")
	}
	info := Info{
		Platform:    IOS,
		BundleID:    clean(p.BundleID),
		Name:        firstNonEmpty(p.DisplayName, p.Name, strings.TrimSuffix(path.Base(dir), ".app")),
		Version:     firstNonEmpty(p.Version, p.Build),
		BuildNumber: firstNonEmpty(p.Build, p.Version),
		MinOS:       clean(p.MinOS),
		IconPNG:     ipaIcon(a, dir, p),
		Signing:     SigningNone,
	}
	if profile, err := a.read(dir + "embedded.mobileprovision"); err == nil {
		if err := applyProfile(&info, profile); err != nil {
			return Info{}, err
		}
	}
	return info, nil
}

// ipaIcon picks the largest icon. Xcode names them like AppIcon60x60@2x.png and
// lists them without the scale and extension.
func ipaIcon(a *archive, dir string, p infoPlist) []byte {
	prefixes := slices.Concat(p.Icons.Primary.Files, p.IconsPad.Primary.Files, p.LegacyIcons)
	if p.LegacyIcon != "" {
		prefixes = append(prefixes, p.LegacyIcon)
	}
	if len(prefixes) == 0 {
		prefixes = []string{"AppIcon"}
	}
	for i := range prefixes {
		prefixes[i] = strings.TrimSuffix(prefixes[i], ".png")
	}
	var names []string
	for name := range a.files {
		base, ok := strings.CutPrefix(name, dir)
		if !ok || strings.Contains(base, "/") || !strings.HasSuffix(base, ".png") {
			continue
		}
		if slices.ContainsFunc(prefixes, func(pre string) bool { return pre != "" && strings.HasPrefix(base, pre) }) {
			names = append(names, name)
		}
	}
	return largestIcon(a, names)
}
