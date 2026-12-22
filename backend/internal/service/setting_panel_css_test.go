//go:build unit

package service

import (
	_ "embed"
	"testing"

	"github.com/stretchr/testify/require"
)

//go:embed testdata/panel-design-theme-v1.css
var previousBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v2.css
var secondBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v3.css
var thirdBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v4.css
var fourthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v5.css
var fifthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v6.css
var sixthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v7.css
var seventhBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v8.css
var eighthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v9.css
var ninthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v10.css
var tenthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v11.css
var eleventhBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v12.css
var twelfthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v13.css
var thirteenthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v14.css
var fourteenthBuiltInPanelCSS string

//go:embed testdata/panel-design-theme-v15.css
var fifteenthBuiltInPanelCSS string

func TestPanelCustomCSSUpdatesOnlyUnchangedBuiltInTheme(t *testing.T) {
	old := PanelCustomCSSFile{ID: builtInPanelCSSID, Name: "My theme", Enabled: true, CSS: previousBuiltInPanelCSS}
	custom := PanelCustomCSSFile{ID: "extra", Name: "extra.css", Enabled: true, CSS: ".card { color: red }"}
	upgraded := normalizePanelCustomCSS(PanelCustomCSS{Enabled: true, Version: 2, Files: []PanelCustomCSSFile{custom, old}})
	require.Equal(t, custom, upgraded.Files[0])
	require.Equal(t, builtInPanelCSS, upgraded.Files[1].CSS)
	require.Equal(t, old.Name, upgraded.Files[1].Name)
	require.True(t, upgraded.Files[1].Enabled)

	old.CSS = secondBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)

	old.CSS = thirdBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, thirdBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = fourthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, fourthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = fifthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, fifthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = sixthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, sixthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = seventhBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, seventhBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = eighthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, eighthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = ninthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, ninthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = tenthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, tenthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = eleventhBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, eleventhBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = twelfthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, twelfthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = thirteenthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, thirteenthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = fourteenthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, fourteenthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS = fifteenthBuiltInPanelCSS
	upgraded = normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, builtInPanelCSS, upgraded.Files[0].CSS)
	require.True(t, upgraded.Files[0].Enabled)
	require.NotEqual(t, fifteenthBuiltInPanelCSS, builtInPanelCSS, "the current preset must differ from every snapshot")

	old.CSS += "\n/* user modification */"
	modified := normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{old}})
	require.Equal(t, old, modified.Files[0])

	removed := normalizePanelCustomCSS(PanelCustomCSS{Version: 2, Files: []PanelCustomCSSFile{custom}})
	require.Equal(t, []PanelCustomCSSFile{custom}, removed.Files)
}
