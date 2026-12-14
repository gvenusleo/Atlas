package gui

import (
	"slices"

	s "github.com/egoist/mygo/style"
)

// defaultScheme 是偏好里没有配色、或配色不认识时用的配色的 id。
const defaultScheme = "atlas"

// schemeChoice 是 schemeChoices 里的一项：id 存进偏好，name 显示在设置页里。
type schemeChoice struct {
	id, name string
	scheme   scheme
}

// schemeChoices 是设置页里可选的配色，专属默认配色在最前，其余按名称的字母顺序排列。
var schemeChoices = []schemeChoice{
	{"atlas", "Atlas", scheme{
		light: palette{
			canvas: s.Hex("#FCFCFD"), subtle: s.Hex("#F3F4F6"),
			border: s.Hex("#E2E5EA"),
			text:   s.Hex("#17191E"), muted: s.Hex("#5F6672"),
			accent: s.Hex("#255C99"), accentFg: s.Hex("#1F518A"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#B83B3B"), success: s.Hex("#23744F"), running: s.Hex("#966618"),
		},
		dark: palette{
			canvas: s.Hex("#16171A"), subtle: s.Hex("#1E2025"),
			border: s.Hex("#2F323A"),
			text:   s.Hex("#E8EAEE"), muted: s.Hex("#9299A6"),
			accent: s.Hex("#3D72AC"), accentFg: s.Hex("#7CB0E8"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#E06C6C"), success: s.Hex("#5BB985"), running: s.Hex("#DFB05C"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#17191E"), s.Hex("#B83B3B"), s.Hex("#23744F"), s.Hex("#966618"),
			s.Hex("#255C99"), s.Hex("#74459E"), s.Hex("#1E6E78"), s.Hex("#6E7582"),
			s.Hex("#525866"), s.Hex("#CC4B4B"), s.Hex("#2C8A5F"), s.Hex("#AF7A1E"),
			s.Hex("#3370B3"), s.Hex("#8958B5"), s.Hex("#278591"), s.Hex("#F3F4F6"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#252830"), s.Hex("#E06C6C"), s.Hex("#5BB985"), s.Hex("#DFB05C"),
			s.Hex("#679FD9"), s.Hex("#AC88D6"), s.Hex("#5AB5BC"), s.Hex("#C9CFD9"),
			s.Hex("#676E7D"), s.Hex("#E88A8A"), s.Hex("#79CA9D"), s.Hex("#E8C178"),
			s.Hex("#86B8EB"), s.Hex("#C0A2E3"), s.Hex("#78C7CD"), s.Hex("#EEF0F4"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#B83B3B"), s.Hex("#23744F"), s.Hex("#255C99"),
			s.Hex("#74459E"), s.Hex("#966618"), s.Hex("#1E6E78"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#E38585"), s.Hex("#76C79A"), s.Hex("#84B6EB"),
			s.Hex("#B895DF"), s.Hex("#E4BA6C"), s.Hex("#6EC2C8"),
		},
	}},
	{"adwaita", "Adwaita", scheme{
		light: palette{
			canvas: s.Hex("#FFFFFF"), subtle: s.Hex("#F6F5F4"),
			border: s.Hex("#DCDCDC"),
			text:   s.Hex("#1D1D20"), muted: s.Hex("#5D5D5D"),
			accent: s.Hex("#12488B"), accentFg: s.Hex("#12488B"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#C01C28"), success: s.Hex("#1A7A4A"), running: s.Hex("#8A5F35"),
		},
		dark: palette{
			canvas: s.Hex("#1C1C1F"), subtle: s.Hex("#26262A"),
			border: s.Hex("#3D3D43"),
			text:   s.Hex("#F6F5F4"), muted: s.Hex("#9C9AA2"),
			accent: s.Hex("#2F6FC7"), accentFg: s.Hex("#7AB4FF"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#FF6B6B"), success: s.Hex("#57E389"), running: s.Hex("#F8E45C"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#1D1D20"), s.Hex("#C01C28"), s.Hex("#26A269"), s.Hex("#A2734C"),
			s.Hex("#12488B"), s.Hex("#A347BA"), s.Hex("#2AA1B3"), s.Hex("#C2C2C2"),
			s.Hex("#5D5D5D"), s.Hex("#F66151"), s.Hex("#33D17A"), s.Hex("#E9AD0C"),
			s.Hex("#2A7BDE"), s.Hex("#C061CB"), s.Hex("#33C7DE"), s.Hex("#FFFFFF"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#241F31"), s.Hex("#C01C28"), s.Hex("#2EC27E"), s.Hex("#F5C211"),
			s.Hex("#1E78E4"), s.Hex("#9841BB"), s.Hex("#0AB9DC"), s.Hex("#C0BFBC"),
			s.Hex("#5E5C64"), s.Hex("#ED333B"), s.Hex("#57E389"), s.Hex("#F8E45C"),
			s.Hex("#51A1FF"), s.Hex("#C061CB"), s.Hex("#4FD2FD"), s.Hex("#F6F5F4"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#C01C28"), s.Hex("#1D7B50"), s.Hex("#12488B"),
			s.Hex("#A045B6"), s.Hex("#8D6442"), s.Hex("#1F7785"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#F15C62"), s.Hex("#57E389"), s.Hex("#51A1FF"),
			s.Hex("#C56DCF"), s.Hex("#F8E45C"), s.Hex("#4FD2FD"),
		},
	}},
	{"apple", "Apple", scheme{
		light: palette{
			canvas: s.Hex("#FFFFFF"), subtle: s.Hex("#F5F5F7"),
			border: s.Hex("#D9D9DE"),
			text:   s.Hex("#000000"), muted: s.Hex("#464646"),
			accent: s.Hex("#0869CB"), accentFg: s.Hex("#0869CB"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#CC372E"), success: s.Hex("#1B7A2A"), running: s.Hex("#8A6D00"),
		},
		dark: palette{
			canvas: s.Hex("#1E1E1E"), subtle: s.Hex("#282828"),
			border: s.Hex("#3A3A3C"),
			text:   s.Hex("#FFFFFF"), muted: s.Hex("#A8A8AD"),
			accent: s.Hex("#1F6BC4"), accentFg: s.Hex("#5AA9FF"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#FF6B62"), success: s.Hex("#32D74B"), running: s.Hex("#FFD60A"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#1A1A1A"), s.Hex("#CC372E"), s.Hex("#26A439"), s.Hex("#CDAC08"),
			s.Hex("#0869CB"), s.Hex("#9647BF"), s.Hex("#479EC2"), s.Hex("#98989D"),
			s.Hex("#464646"), s.Hex("#FF453A"), s.Hex("#32D74B"), s.Hex("#E5BC00"),
			s.Hex("#0A84FF"), s.Hex("#BF5AF2"), s.Hex("#69C9F2"), s.Hex("#FFFFFF"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#1A1A1A"), s.Hex("#CC372E"), s.Hex("#26A439"), s.Hex("#CDAC08"),
			s.Hex("#0869CB"), s.Hex("#9647BF"), s.Hex("#479EC2"), s.Hex("#98989D"),
			s.Hex("#464646"), s.Hex("#FF453A"), s.Hex("#32D74B"), s.Hex("#FFD60A"),
			s.Hex("#0A84FF"), s.Hex("#BF5AF2"), s.Hex("#76D6FF"), s.Hex("#FFFFFF"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#C8362D"), s.Hex("#1D7D2C"), s.Hex("#0869CB"),
			s.Hex("#9647BF"), s.Hex("#806B05"), s.Hex("#34748E"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#FF5248"), s.Hex("#32D74B"), s.Hex("#2391FF"),
			s.Hex("#C467F3"), s.Hex("#FFD60A"), s.Hex("#76D6FF"),
		},
	}},
	{"claude", "Claude", scheme{
		light: palette{
			canvas: s.Hex("#FAF9F5"), subtle: s.Hex("#F0EEE6"),
			border: s.Hex("#E0DCD0"),
			text:   s.Hex("#141413"), muted: s.Hex("#51504D"),
			accent: s.Hex("#B85A36"), accentFg: s.Hex("#A84B3A"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#B91C1C"), success: s.Hex("#2E7C4C"), running: s.Hex("#8A6220"),
		},
		dark: palette{
			canvas: s.Hex("#262624"), subtle: s.Hex("#2F2E2B"),
			border: s.Hex("#3D3D3C"),
			text:   s.Hex("#E5E4E1"), muted: s.Hex("#A6A59B"),
			accent: s.Hex("#D97757"), accentFg: s.Hex("#E08A6D"),
			onAccent: s.Hex("#262624"),
			danger:   s.Hex("#F87171"), success: s.Hex("#9ACA86"), running: s.Hex("#E8C96B"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#0A0A0A"), s.Hex("#A84B3A"), s.Hex("#2E7C4C"), s.Hex("#8A6220"),
			s.Hex("#184E95"), s.Hex("#882B4D"), s.Hex("#066049"), s.Hex("#B6B5AA"),
			s.Hex("#51504D"), s.Hex("#E34A4A"), s.Hex("#639900"), s.Hex("#B87700"),
			s.Hex("#3886E5"), s.Hex("#D55382"), s.Hex("#199F70"), s.Hex("#E2E1DA"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#888681"), s.Hex("#D47563"), s.Hex("#9ACA86"), s.Hex("#E8C96B"),
			s.Hex("#6A9BCC"), s.Hex("#9B87F5"), s.Hex("#3CBE8C"), s.Hex("#E2E1DA"),
			s.Hex("#A6A59B"), s.Hex("#F4A9A9"), s.Hex("#A8D166"), s.Hex("#FAB319"),
			s.Hex("#9FC5F4"), s.Hex("#F3AAC5"), s.Hex("#79D7B3"), s.Hex("#EFEEEB"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#A84B3A"), s.Hex("#2C7649"), s.Hex("#184E95"),
			s.Hex("#882B4D"), s.Hex("#896220"), s.Hex("#066049"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#F4A9A9"), s.Hex("#A8D166"), s.Hex("#9FC5F4"),
			s.Hex("#F3AAC5"), s.Hex("#E8C96B"), s.Hex("#79D7B3"),
		},
	}},
	{"cursor", "Cursor", scheme{
		light: palette{
			canvas: s.Hex("#FBFBFB"), subtle: s.Hex("#F3F3F3"),
			border: s.Hex("#D6D6D6"),
			text:   s.Hex("#252525"), muted: s.Hex("#5C5C5C"),
			accent: s.Hex("#2F6A94"), accentFg: s.Hex("#2F6A94"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#B8284B"), success: s.Hex("#17714F"), running: s.Hex("#8A5A00"),
		},
		dark: palette{
			canvas: s.Hex("#141414"), subtle: s.Hex("#1E1E1E"),
			border: s.Hex("#303030"),
			text:   s.Hex("#D4D4D4"), muted: s.Hex("#9A9A9A"),
			accent: s.Hex("#87A6C4"), accentFg: s.Hex("#A5BED9"),
			onAccent: s.Hex("#141414"),
			danger:   s.Hex("#FC6B83"), success: s.Hex("#3FA266"), running: s.Hex("#D2943E"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#252525"), s.Hex("#CF2D56"), s.Hex("#1F8A65"), s.Hex("#A16900"),
			s.Hex("#3C7CAB"), s.Hex("#B8448B"), s.Hex("#4C7F8C"), s.Hex("#AFAFAF"),
			s.Hex("#5C5C5C"), s.Hex("#E75E78"), s.Hex("#55A583"), s.Hex("#C08532"),
			s.Hex("#6299C3"), s.Hex("#D06BA6"), s.Hex("#6F9BA6"), s.Hex("#FFFFFF"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#242424"), s.Hex("#FC6B83"), s.Hex("#3FA266"), s.Hex("#D2943E"),
			s.Hex("#81A1C1"), s.Hex("#B48EAD"), s.Hex("#88C0D0"), s.Hex("#E4E4E4"),
			s.Hex("#4A4A4A"), s.Hex("#FC6B83"), s.Hex("#70B489"), s.Hex("#F1B467"),
			s.Hex("#87A6C4"), s.Hex("#B48EAD"), s.Hex("#88C0D0"), s.Hex("#E4E4E4"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#BE294F"), s.Hex("#1A7355"), s.Hex("#346A93"),
			s.Hex("#A73E7F"), s.Hex("#8C5B00"), s.Hex("#416C77"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#FC6B83"), s.Hex("#70B489"), s.Hex("#87A6C4"),
			s.Hex("#B48EAD"), s.Hex("#F1B467"), s.Hex("#88C0D0"),
		},
	}},
	{"flexoki", "Flexoki", scheme{
		light: palette{
			canvas: s.Hex("#FFFCF0"), subtle: s.Hex("#F2F0E5"),
			border: s.Hex("#DAD5C4"),
			text:   s.Hex("#100F0F"), muted: s.Hex("#6F6E69"),
			accent: s.Hex("#205EA6"), accentFg: s.Hex("#205EA6"),
			onAccent: s.Hex("#FFFCF0"),
			danger:   s.Hex("#AF3029"), success: s.Hex("#5A7009"), running: s.Hex("#8A6900"),
		},
		dark: palette{
			canvas: s.Hex("#100F0F"), subtle: s.Hex("#1C1B1A"),
			border: s.Hex("#343331"),
			text:   s.Hex("#CECDC3"), muted: s.Hex("#A8A69F"),
			accent: s.Hex("#4385BE"), accentFg: s.Hex("#7FB0D9"),
			onAccent: s.Hex("#100F0F"),
			danger:   s.Hex("#E06457"), success: s.Hex("#879A39"), running: s.Hex("#D0A215"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#100F0F"), s.Hex("#AF3029"), s.Hex("#66800B"), s.Hex("#AD8301"),
			s.Hex("#205EA6"), s.Hex("#A02F6F"), s.Hex("#24837B"), s.Hex("#6F6E69"),
			s.Hex("#B7B5AC"), s.Hex("#D14D41"), s.Hex("#879A39"), s.Hex("#D0A215"),
			s.Hex("#4385BE"), s.Hex("#CE5D97"), s.Hex("#3AA99F"), s.Hex("#CECDC3"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#100F0F"), s.Hex("#D14D41"), s.Hex("#879A39"), s.Hex("#D0A215"),
			s.Hex("#4385BE"), s.Hex("#CE5D97"), s.Hex("#3AA99F"), s.Hex("#878580"),
			s.Hex("#575653"), s.Hex("#AF3029"), s.Hex("#66800B"), s.Hex("#AD8301"),
			s.Hex("#205EA6"), s.Hex("#A02F6F"), s.Hex("#24837B"), s.Hex("#CECDC3"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#AF3029"), s.Hex("#5C730A"), s.Hex("#205EA6"),
			s.Hex("#A02F6F"), s.Hex("#866601"), s.Hex("#21766F"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#D66157"), s.Hex("#879A39"), s.Hex("#4B8BC1"),
			s.Hex("#CE5F98"), s.Hex("#D0A215"), s.Hex("#3AA99F"),
		},
	}},
	{"github", "GitHub", scheme{
		light: palette{
			canvas: s.Hex("#FFFFFF"), subtle: s.Hex("#F6F8FA"),
			border: s.Hex("#D1D9E0"),
			text:   s.Hex("#1F2328"), muted: s.Hex("#59636E"),
			accent: s.Hex("#0969DA"), accentFg: s.Hex("#0969DA"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#D1242F"), success: s.Hex("#1A7F37"), running: s.Hex("#9A6700"),
		},
		dark: palette{
			canvas: s.Hex("#0D1117"), subtle: s.Hex("#151B23"),
			border: s.Hex("#3D444D"),
			text:   s.Hex("#F0F6FC"), muted: s.Hex("#9198A1"),
			accent: s.Hex("#1F6FEB"), accentFg: s.Hex("#4493F8"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#F85149"), success: s.Hex("#3FB950"), running: s.Hex("#D29922"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#24292F"), s.Hex("#CF222E"), s.Hex("#116329"), s.Hex("#4D2D00"),
			s.Hex("#0969DA"), s.Hex("#8250DF"), s.Hex("#1B7C83"), s.Hex("#6E7781"),
			s.Hex("#57606A"), s.Hex("#A40E26"), s.Hex("#1A7F37"), s.Hex("#633C01"),
			s.Hex("#218BFF"), s.Hex("#A475F9"), s.Hex("#3192AA"), s.Hex("#8C959F"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#484F58"), s.Hex("#FF7B72"), s.Hex("#3FB950"), s.Hex("#D29922"),
			s.Hex("#58A6FF"), s.Hex("#BC8CFF"), s.Hex("#39C5CF"), s.Hex("#B1BAC4"),
			s.Hex("#6E7681"), s.Hex("#FFA198"), s.Hex("#56D364"), s.Hex("#E3B341"),
			s.Hex("#79C0FF"), s.Hex("#D2A8FF"), s.Hex("#56D4DD"), s.Hex("#FFFFFF"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#CF222E"), s.Hex("#0A3069"), s.Hex("#0550AE"),
			s.Hex("#8250DF"), s.Hex("#953800"), s.Hex("#116329"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#FF7B72"), s.Hex("#A5D6FF"), s.Hex("#79C0FF"),
			s.Hex("#D2A8FF"), s.Hex("#FFA657"), s.Hex("#7EE787"),
		},
	}},
	{"raycast", "Raycast", scheme{
		light: palette{
			canvas: s.Hex("#FFFFFF"), subtle: s.Hex("#F7F7F7"),
			border: s.Hex("#E5E5E5"),
			text:   s.Hex("#000000"), muted: s.Hex("#6E6E6E"),
			accent: s.Hex("#0968C2"), accentFg: s.Hex("#0968C2"),
			onAccent: s.Hex("#FFFFFF"),
			danger:   s.Hex("#B12424"), success: s.Hex("#006B4F"), running: s.Hex("#96600A"),
		},
		dark: palette{
			canvas: s.Hex("#1A1A1A"), subtle: s.Hex("#232323"),
			border: s.Hex("#333333"),
			text:   s.Hex("#FFFFFF"), muted: s.Hex("#9A9A9A"),
			accent: s.Hex("#56C2FF"), accentFg: s.Hex("#7DD1FF"),
			onAccent: s.Hex("#14141A"),
			danger:   s.Hex("#FF5360"), success: s.Hex("#59D499"), running: s.Hex("#FFC531"),
		},
		lightANSI: [16]s.Color{
			s.Hex("#000000"), s.Hex("#B12424"), s.Hex("#006B4F"), s.Hex("#F8A300"),
			s.Hex("#138AF2"), s.Hex("#9A1B6E"), s.Hex("#3EB8BF"), s.Hex("#BFBFBF"),
			s.Hex("#000000"), s.Hex("#B12424"), s.Hex("#006B4F"), s.Hex("#F8A300"),
			s.Hex("#138AF2"), s.Hex("#9A1B6E"), s.Hex("#3EB8BF"), s.Hex("#FFFFFF"),
		},
		darkANSI: [16]s.Color{
			s.Hex("#000000"), s.Hex("#FF5360"), s.Hex("#59D499"), s.Hex("#FFC531"),
			s.Hex("#56C2FF"), s.Hex("#CF2F98"), s.Hex("#52EEE5"), s.Hex("#FFFFFF"),
			s.Hex("#4C4C4C"), s.Hex("#FF6363"), s.Hex("#59D499"), s.Hex("#FFC531"),
			s.Hex("#56C2FF"), s.Hex("#CF2F98"), s.Hex("#52EEE5"), s.Hex("#FFFFFF"),
		},
		lightTokens: [6]s.Color{
			s.Hex("#B12424"), s.Hex("#006B4F"), s.Hex("#0F6EC2"),
			s.Hex("#9A1B6E"), s.Hex("#956200"), s.Hex("#28777C"),
		},
		darkTokens: [6]s.Color{
			s.Hex("#FF6363"), s.Hex("#59D499"), s.Hex("#56C2FF"),
			s.Hex("#DA60B0"), s.Hex("#FFC531"), s.Hex("#52EEE5"),
		},
	}},
}

// schemeIndex 是 id 在 schemeChoices 里的位置；不认识的 id 取默认配色的位置。
func schemeIndex(id string) int {
	find := func(id string) int {
		return slices.IndexFunc(schemeChoices, func(it schemeChoice) bool { return it.id == id })
	}
	if i := find(id); i >= 0 {
		return i
	}
	return find(defaultScheme)
}
