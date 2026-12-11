package toolchain

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

// Asset is one release archive and the binary inside it.
type Asset struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
	// Member is the archive path of the binary, such as uv-<target>/uv.
	Member string `json:"member"`
}

// Pin is the release weg installs for a tool, with one asset per platform
// keyed by GOOS/GOARCH.
type Pin struct {
	Version string           `json:"version"`
	Assets  map[string]Asset `json:"assets"`
}

//go:embed pins.json
var pinsJSON []byte

// pins holds the releases weg installs. Tests replace it.
var pins = mustParsePins(pinsJSON)

// mustParsePins decodes the embedded pins. They are fixed at build time and
// a test decodes them, so a failure here is a broken build.
func mustParsePins(data []byte) map[Tool]Pin {
	var p map[Tool]Pin
	if err := json.Unmarshal(data, &p); err != nil {
		panic(fmt.Sprintf("toolchain: decode pins.json: %v", err))
	}
	return p
}

// pinned returns the release and asset weg installs for t on e's platform.
func pinned(t Tool, e Env) (Pin, Asset, bool) {
	p, ok := pins[t]
	if !ok {
		return Pin{}, Asset{}, false
	}
	a, ok := p.Assets[e.GOOS+"/"+e.GOARCH]
	return p, a, ok
}
