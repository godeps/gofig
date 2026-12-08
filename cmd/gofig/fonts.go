package main

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"os"

	"github.com/godeps/gofig/render/fontfallback"
)

// fontsCommand reports supported installed Alibaba font families. This is
// metadata-only. It neither downloads third-party fonts nor changes licenses.
func fontsCommand(args []string, stdout, stderr io.Writer) error {
	flags := commandFlags("fonts", stderr)
	install := flags.Bool("install-alibaba", false, "install original Alibaba PuHuiTi 3.0 TTF locally from official source")
	dest := flags.String("dir", "", "installation directory (default: ~/.local/share/fonts/gofig)")
	if err := parseFlags(flags, args); err != nil {
		return err
	}
	if *install {
		if *dest == "" {
			var e error
			*dest, e = defaultAlibabaFontDir()
			if e != nil {
				return e
			}
		}
		if err := installAlibabaOfficial(context.Background(), *dest); err != nil {
			return err
		}
		if err := os.Setenv("GOFIG_FONT_DIR", *dest); err != nil {
			return err
		}
	} else if *dest != "" {
		return errors.New("--dir requires --install-alibaba")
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
