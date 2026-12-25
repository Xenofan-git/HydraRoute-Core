package ui

import (
	"strings"
	"testing"
)

func TestGeoDataUpdateControlsUseExplicitVerifiedSources(t *testing.T) {
	js := string(mustReadStatic(t, "app.js"))
	for _, fragment := range []string{
		`data-preset-open`, `data-preset-operation`, `geoRunPreset(p,b,status)`,
		`id="geoDownloadUseProxy"`, `id="geoDownloadProfile"`, `geoNetworkDownloadReady()`,
		`api('/v1/geodata/preset-update','POST',{name:geoSourceKey(p.name),download_channel:geoDownloadSaved})`,
		`'/v1/geodata/preset-update?id='+encodeURIComponent(id)`,
		`id="geoListForm"`, `geoLoadFields(entry,k,true)`,
		`pattern="[A-Fa-f0-9]{64}"`,
		`geoInstallFromForm(f,f.elements.name.value,['geoip','geosite'])`,
		`/^[a-f0-9]{64}$/i.test(x.sha256)`,
	} {
		if !strings.Contains(js, fragment) {
			t.Errorf("GeoData UI missing %q", fragment)
		}
	}
	if strings.Contains(js, `data-preset-form=`) {
		t.Fatal("ready sources must not require the manual source form")
	}
}
func TestGeoDataUpdateUIHasNoImplicitActivation(t *testing.T) {
	js := string(mustReadStatic(t, "app.js"))
	for _, fragment := range []string{`setInterval(submitGeoDataUpdate`, `setTimeout(submitGeoDataUpdate`, `setInterval(geoRunPreset`, `setTimeout(geoRunPreset`} {
		if strings.Contains(js, fragment) {
			t.Fatal("GeoData activation must be user initiated")
		}
	}
	if !strings.Contains(js, `await api('/v1/geodata/preset-update','POST',{name:geoSourceKey(p.name),download_channel:geoDownloadSaved})`) {
		t.Fatal("ready source must start a named server operation")
	}
}
