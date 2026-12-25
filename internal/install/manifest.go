package install

import (
	"net/url"

	"howett.net/plist"
)

type asset struct {
	Kind       string `plist:"kind"`
	URL        string `plist:"url"`
	NeedsShine *bool  `plist:"needs-shine,omitempty"`
}

type item struct {
	Assets   []asset `plist:"assets"`
	Metadata struct {
		BundleID string `plist:"bundle-identifier"`
		Version  string `plist:"bundle-version"`
		Kind     string `plist:"kind"`
		Title    string `plist:"title"`
		// "platform-identifier" is left out on purpose: developers report it
		// can cause "not compatible with this platform" failures.
	} `plist:"metadata"`
}

type Manifest struct {
	BundleID, Version, Title string
	AppURL, IconURL          string
}

// Plist renders the file iOS reads to install an app.
func (m Manifest) Plist() ([]byte, error) {
	var it item
	it.Assets = []asset{{Kind: "software-package", URL: m.AppURL}}
	if m.IconURL != "" {
		shine := false
		it.Assets = append(it.Assets,
			asset{Kind: "display-image", URL: m.IconURL, NeedsShine: &shine},
			asset{Kind: "full-size-image", URL: m.IconURL, NeedsShine: &shine})
	}
	it.Metadata.BundleID, it.Metadata.Version = m.BundleID, m.Version
	it.Metadata.Kind, it.Metadata.Title = "software", m.Title
	return plist.MarshalIndent(map[string]any{"items": []item{it}}, plist.XMLFormat, "  ")
}

// ITMSLink opens the iOS install prompt. The manifest URL has to be fully
// percent-encoded because it is itself a query parameter.
func ITMSLink(manifestURL string) string {
	return "itms-services://?action=download-manifest&url=" + url.QueryEscape(manifestURL)
}
