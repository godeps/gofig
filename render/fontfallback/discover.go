package fontfallback

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Discover finds a bounded, repeatably ordered set of installed font
// files in platform font directories. A supplied list of roots replaces the
// defaults, useful for applications with custom packaged font directories.
// It does not invoke a shell, download fonts or traverse symlinked directories.
func Discover(roots ...string) []string {
	if len(roots) == 0 {
		roots = []string{"/usr/share/fonts/truetype", "/usr/share/fonts/opentype", "/usr/local/share/fonts", "/Library/Fonts", "/System/Library/Fonts", filepath.Join(os.Getenv("WINDIR"), "Fonts")}
		if home, e := os.UserHomeDir(); e == nil {
			roots = append(roots, filepath.Join(home, ".local/share/fonts"), filepath.Join(home, "Library/Fonts"))
		}
		// An operator-provided local font directory is optional.
		if dir := os.Getenv("GOFIG_FONT_DIR"); filepath.IsAbs(dir) {
			roots = append([]string{dir}, roots...)
		}
	}
	// Specific CJK family names precede broad Latin names to preserve fallback
	// matching for Chinese + Latin posters across minimal Linux installations.
	names := []string{
		"alibabapuhuiti", "alibabapuhuisans", "阿里巴巴普惠体", "阿里普惠体", "alibabasans", "阿里巴巴西文字体", "阿里巴巴普惠体西文", "notosanssc", "notosanstc", "notosansjp", "notosanskr", "notosanscjk", "sourcehansans",
		"notoserifcjk", "sourcehanserif", "lxgwwenkai", "sarasa", "wenquanyi", "droidsansfallback", "alimamashuhei", "alimamafangyuan", "alimamadongfang", "alimamadaoli", "alimamalingdong", "阿里妈妈数黑体", "阿里妈妈方圆体", "阿里妈妈东方大楷", "阿里妈妈刀隶体", "阿里妈妈灵动体", "dingtalkjinbu", "dingtalksans", "钉钉进步体",
		"hiraginosansgb", "stheiti", "pingfang", "msyh", "simhei", "simsun",
		"notonaskharabic", "notosansdevanagari", "notosans", "notoserif", "inter", "roboto", "opensans",
		"sourcesans3", "ibmplexsans", "dejavusans", "liberationsans", "lato", "montserrat", "poppins", "ubuntu",
		"jetbrainsmono", "firasans", "cascadiacode",
	}
	type candidate struct {
		path  string
		rank  int
		style int
	}
	var found []candidate
	seen := map[string]bool{}
	for _, root := range roots {
		if root == "" || !filepath.IsAbs(root) {
			continue
		}
		if _, err := os.Stat(root); err != nil {
			continue
		}
		count := 0
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return filepath.SkipDir
			}
			depth := strings.Count(strings.TrimPrefix(p, root), string(filepath.Separator))
			if d.IsDir() {
				if depth > 5 {
					return filepath.SkipDir
				}
				return nil
			}
			count++
			if count > 800 {
				return filepath.SkipAll
			}
			if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
				return nil
			}
			info, e := d.Info()
			if e != nil || info.Size() > maxFontBytes || info.Size() < 12 {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext != ".ttf" && ext != ".otf" && ext != ".ttc" && ext != ".otc" {
				return nil
			}
			base := normalize(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
			rank := -1
			for i, part := range names {
				if strings.Contains(base, part) {
					rank = i
					break
				}
			}
			if rank < 0 || seen[p] {
				return nil
			}
			seen[p] = true
			style := 0
			if strings.Contains(base, "bold") || strings.Contains(base, "semibold") || strings.Contains(base, "demi") {
				style += 3
			}
			if strings.Contains(base, "italic") || strings.Contains(base, "oblique") {
				style += 4
			}
			if strings.Contains(base, "light") {
				style += 2
			}
			found = append(found, candidate{p, rank, style})
			return nil
		})
	}
	sort.Slice(found, func(i, j int) bool {
		if found[i].rank == found[j].rank {
			if found[i].style != found[j].style {
				return found[i].style < found[j].style
			}
			return found[i].path < found[j].path
		}
		return found[i].rank < found[j].rank
	})
	// Keep one regular face for each family first. Only after distinct
	// families have been discovered do secondary weights fill any space.
	unique := make([]candidate, 0, maxFonts-1)
	byFamily := make(map[int]int)
	for _, f := range found {
		if byFamily[f.rank] > 0 {
			continue
		}
		unique = append(unique, f)
		byFamily[f.rank]++
		if len(unique) >= maxFonts-1 {
			break
		}
	}
	if len(unique) < maxFonts-1 {
		for _, f := range found {
			if byFamily[f.rank] != 1 {
				continue
			}
			duplicate := false
			for _, selected := range unique {
				if selected.path == f.path {
					duplicate = true
					break
				}
			}
			if duplicate {
				continue
			}
			unique = append(unique, f)
			byFamily[f.rank]++
			if len(unique) >= maxFonts-1 {
				break
			}
		}
	}
	found = unique
	out := make([]string, len(found))
	for i, f := range found {
		out[i] = f.path
	}
	return out
}
