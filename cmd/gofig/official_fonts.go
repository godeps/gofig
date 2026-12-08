// Official Alibaba PuHuiTi font installation is strictly local provisioning.
// The font files must NOT be packaged inside GoFIG source, modules or releases.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/godeps/gofig/render/fontfallback"
)

type alibabaOfficialFont struct {
	file   string
	url    string
	digest string
	size   int64
}

// Download URLs are copied from the Alibaba Fonts official website's own
// downloadable family registry; the hashes pin genuine unmodified TTF bytes.
// No arbitrary URL input and no fallback to unofficial mirrors.
var officialPuHuiTi = []alibabaOfficialFont{
	{"AlibabaPuHuiTi-3-55-Regular.ttf",
		"https://fonts.alibabadesign.com/AlibabaPuHuiTi-3/AlibabaPuHuiTi-3-55-Regular/AlibabaPuHuiTi-3-55-Regular.ttf",
		"be33bc8d45ced30fa5c542f6f056565baf85003d4e079522110d76016f8a04e2", 8532824},
	{"AlibabaPuHuiTi-3-75-SemiBold.ttf",
		"https://fonts.alibabadesign.com/AlibabaPuHuiTi-3/AlibabaPuHuiTi-3-75-SemiBold/AlibabaPuHuiTi-3-75-SemiBold.ttf",
		"463818f16d73e8bca7c4a1478db0304bd0aaaaeb6c689476744d4713aa0bd7dc", 8375164},
	{"AlibabaPuHuiTi-3-85-Bold.ttf",
		"https://fonts.alibabadesign.com/AlibabaPuHuiTi-3/AlibabaPuHuiTi-3-85-Bold/AlibabaPuHuiTi-3-85-Bold.ttf",
		"d50f483fd8d9f95f9edbecdc199aee5fa9ddc5db8027f0d80334c3f502af61c8", 8371268},
}

const alibabaLicenseURL = "https://www.yuque.com/yiguang-wkqc2/puhuiti/nus9wiinq4aeiegy"
const alibabaOfficialPage = "https://www.alibabafonts.com/#/font"

func defaultAlibabaFontDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "fonts", "gofig"), nil
}

func installAlibabaOfficial(ctx context.Context, dest string) error {
	client := &http.Client{Timeout: 90 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}
	return installAlibabaFonts(ctx, dest, client, officialPuHuiTi)
}

func installAlibabaFonts(ctx context.Context, dest string, client *http.Client, assets []alibabaOfficialFont) error {
	if !filepath.IsAbs(dest) || strings.ContainsRune(dest, 0) {
		return errors.New("official Alibaba font installation requires an absolute directory")
	}
	if len(assets) == 0 || len(assets) > 3 {
		return errors.New("invalid official font list")
	}
	if client == nil {
		return errors.New("missing HTTPS client")
	}
	if err := os.MkdirAll(dest, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dest)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("official font destination must be a real directory")
	}
	for _, asset := range assets {
		if asset.file == "" || filepath.Base(asset.file) != asset.file || asset.size <= 0 || asset.size > 16<<20 || len(asset.digest) != 64 {
			return errors.New("invalid official font metadata")
		}
		filename := filepath.Join(dest, asset.file)
		if stat, e := os.Lstat(filename); e == nil {
			if !stat.Mode().IsRegular() {
				return fmt.Errorf("%s: existing nonregular font", filename)
			}
			if err := verifyAlibabaFont(filename, asset); err != nil {
				return fmt.Errorf("installed official font differs; refusing overwrite: %w", err)
			}
			continue
		} else if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		tmp, err := os.CreateTemp(dest, ".gofig-official-*.tmp")
		if err != nil {
			return err
		}
		func() {
			defer os.Remove(tmp.Name())
			defer tmp.Close()
			err = downloadAlibabaFont(ctx, client, asset, tmp)
			if err != nil {
				return
			}
			if err = tmp.Sync(); err != nil {
				return
			}
			if err = tmp.Close(); err != nil {
				return
			}
			if err = verifyAlibabaFont(tmp.Name(), asset); err != nil {
				return
			}
			err = os.Link(tmp.Name(), filename) // never replace existing operator files
			if errors.Is(err, os.ErrExist) {
				err = verifyAlibabaFont(filename, asset)
			}
		}()
		if err != nil {
			return fmt.Errorf("official font %s: %w", asset.file, err)
		}
	}
	return writeAlibabaFontProvenance(dest, assets)
}

func writeAlibabaFontProvenance(dest string, assets []alibabaOfficialFont) error {
	path := filepath.Join(dest, "GOFIG-ALIBABA-PUHUITI-3-SOURCE.txt")
	var text strings.Builder
	fmt.Fprintln(&text, "Alibaba PuHuiTi 3.0 · original fonts installed from Alibaba official CDN")
	fmt.Fprintln(&text, "Owner: Alibaba (China) Co., Ltd. · Source: "+alibabaOfficialPage)
	fmt.Fprintln(&text, "Legal statement: "+alibabaLicenseURL)
	fmt.Fprintln(&text, "Free commercial use is not permission to repackage or redistribute this font.")
	fmt.Fprintln(&text, "Only original font bytes are installed. This is not an Open Font License.")
	for _, f := range assets {
		fmt.Fprintf(&text, "%s  %d  sha256:%s  %s\n", f.file, f.size, f.digest, f.url)
	}
	content := []byte(text.String())
	if previous, err := os.ReadFile(path); err == nil {
		if string(previous) == string(content) {
			return nil
		}
		return errors.New("existing font source receipt differs; refusing overwrite")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	tmp, err := os.CreateTemp(dest, ".gofig-alibaba-source-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err = tmp.Write(content); err != nil {
		return err
	}
	if err = tmp.Sync(); err != nil {
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Link(tmp.Name(), path); errors.Is(err, os.ErrExist) {
		return errors.New("font source receipt was concurrently installed")
	}
	return err
}

func downloadAlibabaFont(ctx context.Context, client *http.Client, asset alibabaOfficialFont, dest *os.File) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.url, nil)
	if err != nil {
		return err
	}
	if req.URL.Scheme != "https" && req.URL.Hostname() != "127.0.0.1" {
		return errors.New("font download requires HTTPS")
	}
	if req.URL.Scheme == "https" && req.URL.Hostname() != "fonts.alibabadesign.com" {
		return errors.New("font download origin is not Alibaba Fonts")
	}
	req.Header.Set("Referer", alibabaOfficialPage)
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; GoFIG official font installer)")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("official font endpoint HTTP %d", res.StatusCode)
	}
	if res.ContentLength >= 0 && res.ContentLength != asset.size {
		return errors.New("official font size differs from pinned release")
	}
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(dest, sum), io.LimitReader(res.Body, asset.size+1))
	if err != nil {
		return err
	}
	if n != asset.size || hex.EncodeToString(sum.Sum(nil)) != asset.digest {
		return errors.New("official font SHA-256 or length mismatch")
	}
	return nil
}

func verifyAlibabaFont(filename string, asset alibabaOfficialFont) error {
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	if !stat.Mode().IsRegular() || stat.Size() != asset.size {
		return errors.New("font size mismatch")
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, f); err != nil {
		return err
	}
	if hex.EncodeToString(digest.Sum(nil)) != asset.digest {
		return errors.New("font SHA-256 mismatch")
	}
	catalog, err := fontfallback.Open(filename)
	if err != nil {
		return err
	}
	if !catalog.HasInstalledFamily("Alibaba PuHuiTi 3.0") {
		return errors.New("font internal family does not match Alibaba PuHuiTi 3.0")
	}
	return nil
}
