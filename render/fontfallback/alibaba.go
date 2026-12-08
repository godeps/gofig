package fontfallback

import "slices"

// FontPreset describes a known font family usable when the operator has
// installed its files. This is a matching registry, not a license grant.
// Free commercial use does not imply a redistributable open-font license.
type FontPreset struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Aliases     []string `json:"aliases"`
	Usage       string   `json:"usage"`
	Licensing   string   `json:"licensing"`
	OfficialURL string   `json:"officialUrl"`
	Bundled     bool     `json:"bundled"`
}

var alibabaFontPresets = []FontPreset{
	{ID: "alibaba-puhuiti", Name: "阿里巴巴普惠体 3.0", Aliases: []string{"Alibaba PuHuiTi", "Alibaba PuHuiTi 3.0", "Alibaba PuHuiTi 3", "Alibaba PuHui Sans", "阿里巴巴普惠体", "阿里普惠体"}, Usage: "ui-body", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "alibaba-sans", Name: "Alibaba Sans", Aliases: []string{"阿里巴巴西文字体", "阿里巴巴普惠体西文", "AlibabaSans"}, Usage: "latin", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "alimama-shuhei", Name: "阿里妈妈数黑体", Aliases: []string{"Alimama ShuHeiTi", "Alimama ShuHei", "AlimamaShuHeiTi"}, Usage: "display", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "alimama-fangyuan", Name: "阿里妈妈方圆体", Aliases: []string{"Alimama FangYuanTi", "Alimama FangYuan", "AlimamaFangYuanTi"}, Usage: "display-variable", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "alimama-dongfang", Name: "阿里妈妈东方大楷", Aliases: []string{"Alimama DongFangDaKai", "Alimama DongFang"}, Usage: "display", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "alimama-daoli", Name: "阿里妈妈刀隶体", Aliases: []string{"Alimama DaoLiTi", "Alimama DaoLi"}, Usage: "display", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "alimama-lingdong", Name: "阿里妈妈灵动体", Aliases: []string{"Alimama LingDongTi", "Alimama LingDong"}, Usage: "display", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
	{ID: "dingtalk-jinbu", Name: "钉钉进步体", Aliases: []string{"DingTalk JinBuTi", "DingTalk Sans", "DingTalk Jinbu"}, Usage: "display", Licensing: "vendor-free-commercial", OfficialURL: "https://www.alibabafonts.com/"},
}

// DefaultFamily prefers the official PuHuiTi 3.0 family only when it has
// actually been installed by the operator. Otherwise it retains the previous
// Noto Sans SC default. Saved FIG documents are never rewritten.
func DefaultFamily() string {
	catalog, err := NewDefault()
	if err == nil && catalog.HasInstalledFamily("Alibaba PuHuiTi 3.0") {
		return "Alibaba PuHuiTi 3.0"
	}
	return "Noto Sans SC"
}

// AlibabaFontPresets returns independent metadata about supported families.
// Their font binaries are not bundled or downloaded.
func AlibabaFontPresets() []FontPreset {
	out := slices.Clone(alibabaFontPresets)
	for i := range out {
		out[i].Aliases = slices.Clone(out[i].Aliases)
	}
	return out
}

func alibabaFamilyID(family string) string {
	name := normalize(family)
	for _, preset := range alibabaFontPresets {
		if matchAlias(name, normalize(preset.Name)) {
			return preset.ID
		}
		for _, alias := range preset.Aliases {
			if matchAlias(name, normalize(alias)) {
				return preset.ID
			}
		}
	}
	return ""
}

// A real font's family record may have a trailing weight or style, e.g.
// "Alibaba PuHuiTi 3.0 55 Regular". Only accept specific style suffixes.
func matchAlias(actual, alias string) bool {
	if actual == alias {
		return true
	}
	if len(alias) < 7 || len(actual) <= len(alias) || actual[:len(alias)] != alias {
		return false
	}
	suffix := actual[len(alias):]
	for _, word := range []string{"regular", "medium", "semibold", "demibold", "bold", "extrabold", "light", "extralight", "thin", "black", "heavy", "italic", "variable", "normal", "upright"} {
		if suffix == word {
			return true
		}
		if len(suffix) > len(word) && suffix[len(suffix)-len(word):] == word {
			prefix := suffix[:len(suffix)-len(word)]
			switch prefix {
			case "35", "45", "55", "65", "75", "85", "95", "105", "115":
				return true
			}
		}
	}
	return false
}

func isDisplayOnlyAlibaba(family string) bool {
	id := alibabaFamilyID(family)
	for _, preset := range alibabaFontPresets {
		if preset.ID == id {
			return preset.Usage == "display" || preset.Usage == "display-variable"
		}
	}
	return false
}
