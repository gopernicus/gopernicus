package theme

import (
	"strings"
	"testing"

	"github.com/gopernicus/gopernicus/pockets/cms/views/base/themetest"
)

// TestThemeRendersEveryPage renders every page this host's site can show, so a
// template edit that breaks a page fails here instead of in production.
func TestThemeRendersEveryPage(t *testing.T) {
	out := themetest.Run(t, FS(), themetest.Schema{})
	if !strings.Contains(out["home"], "custom theme · powered by the gopernicus CMS pocket") {
		t.Errorf("home page lacks this host's footer edit:\n%s", out["home"])
	}
}
