package main

import (
	"encoding/json/v2"
	"io"

	"github.com/godeps/gofig/render/fontfallback"
)

// fontsCommand reports supported installed Alibaba font families. This is
// metadata-only. It neither downloads third-party fonts nor changes licenses.
func fontsCommand(args []string, stdout, stderr io.Writer) error {
	flags := commandFlags("fonts", stderr)
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	c, err := fontfallback.NewDefault()
	if err != nil {
		return err
	}
	type family struct {
		fontfallback.FontPreset
		Installed bool `json:"installed"`
	}
	data := struct {
		Families    []family `json:"families"`
		LoadedFaces int      `json:"loadedFaces"`
	}{Families: make([]family, 0), LoadedFaces: len(c.Faces())}
	for _, p := range fontfallback.AlibabaFontPresets() {
		installed := c.HasInstalledFamily(p.Name)
		if !installed {
			for _, name := range p.Aliases {
				if c.HasInstalledFamily(name) {
					installed = true
					break
				}
			}
		}
		data.Families = append(data.Families, family{FontPreset: p, Installed: installed})
	}
	if err := json.MarshalWrite(stdout, data); err != nil {
		return err
	}
	_, err = io.WriteString(stdout, "\n")
	return err
}
