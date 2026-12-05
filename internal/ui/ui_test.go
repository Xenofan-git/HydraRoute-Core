package ui

import (
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestDashboardServesRoutingEditorScript(t *testing.T) {
	r := httptest.NewRequest("GET", "/app.js", nil)
	w := httptest.NewRecorder()
	Handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("GET /app.js status=%d", w.Code)
	}
	if got := w.Header().Get("Content-Type"); !strings.Contains(got, "javascript") {
		t.Fatalf("app.js content type=%q", got)
	}
	if !strings.Contains(w.Body.String(), "function saveRouting()") {
		t.Fatal("served app.js does not contain routing editor")
	}
	if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing dashboard security headers: %v", w.Header())
	}
}

func TestDashboardIncludesPerProfileServerPickerWorkflow(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, required := range []string{
		`data-preview-servers=`,
		`/v1/profiles/preview`,
		`/v1/profiles`,
		`missing_picked`,
		`missing_excluded`,
		`pick_mode`,
		`class="pick-node"`,
		`subscription-backdrop`,
		`pickAllNodes`,
		`excludeOffline`,
		`refreshSubscription`,
		`probeSubscription`,
		`filterInclude`,
		`filterExclude`,
		`autoUpdateSubscription`,
		`/v1/refresh/status`,
		`/v1/profiles/ping`,
		`text/event-stream`,
		`msg.echo`,
		`msg.ping`,
		`Поток опроса завершился до получения итогового события`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("dashboard server picker is missing %q", required)
		}
	}
}

func TestRoutingEditorSplitsMultilineValuesCorrectly(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, field := range []string{"geo_values", "host_values"} {
		parser := "String(f.get('" + field + "')||'').split(/[\\r\\n,]+/)"
		if !strings.Contains(script, parser) {
			t.Fatalf("routing editor must split both destination fields on CR/LF and commas: %q", parser)
		}
	}
	// Mirror the JavaScript character-class semantics to guard the multiline
	// contract even on build hosts without an installed JavaScript runtime.
	re, err := regexp.Compile(`[\r\n,]+`)
	if err != nil {
		t.Fatal(err)
	}
	got := re.Split("domain:one.example\r\ndomain:two.example,domain:three.example", -1)
	want := []string{"domain:one.example", "domain:two.example", "domain:three.example"}
	if len(got) != len(want) {
		t.Fatalf("split result=%q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("split result=%q, want %q", got, want)
		}
	}
}

func TestObservatoryUISeparatesStaleFromOffline(t *testing.T) {
	data, err := os.ReadFile("static/app.js")
	if err != nil {
		t.Fatal(err)
	}
	js := string(data)
	if !strings.Contains(js, "st.stale?'устарело'") || !strings.Contains(js, "!s.stale&&!s.alive") || !strings.Contains(js, "!st.stale&&!st.alive") {
		t.Fatal("UI must label stale measurements separately and exclude them from offline auto-selection")
	}
}

func TestDashboardIncludesHealthMonitorAndStructuredEventJournal(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, required := range []string{
		"Health Monitor",
		"Журнал событий",
		"/v1/health/monitor",
		"/v1/health/settings",
		"/v1/health/check",
		"/v1/events?limit=50",
		"/v1/events",
		"fail_threshold",
		"recover_threshold",
	} {
		if !strings.Contains(script, required) {
			t.Errorf("dashboard is missing %q", required)
		}
	}
}

func TestSmartHealthReplacesTerminalTab(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, required := range []string{
		`data-network-tab="smart-health">Smart Health Monitor`,
		`state.networkTab==='smart-health'?networkSmartHealth()`,
		`healthMonitorCard()+healthSettingsCard()+diagnosticCard()`,
	} {
		if !strings.Contains(script, required) {
			t.Errorf("missing dedicated Smart Health UI: %q", required)
		}
	}
	for _, obsolete := range []string{`data-network-tab="terminal"`, `function networkTerminal()`, `return healthMonitorCard()+'<div class="grid stats-grid network-monitor-stats">`, `healthSettingsCard()+l7SettingsCard()`, `healthMonitorCard()+diagnosticCard()+`} {
		if strings.Contains(script, obsolete) {
			t.Errorf("obsolete or duplicate UI: %q", obsolete)
		}
	}
}

func TestSmartHealthAlignedSwitches(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{"healthSwitch('healthEnabled'", "healthSwitch('healthWANEnabled'", "healthSwitch('healthAdaptiveEnabled'", `class="health-switch-row"`, `role="switch"`, "$('healthEnabled')?.checked", "$('healthWANEnabled')?.checked", "$('healthAdaptiveEnabled')?.checked"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
	for _, needle := range []string{"grid-template-columns:minmax(0,1fr) 34px;align-items:center", ".health-switch input:checked+.health-switch-track", ".health-switch input:focus-visible+.health-switch-track"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestSmartHealthSettingsSections(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	if !strings.Contains(script, `<details class="health-settings-section health-controls-section"><summary id="healthControlTitle">`) || !strings.Contains(script, `<details class="health-settings-section health-adaptive-section">`) || !strings.Contains(script, `<details class="health-settings-section health-general-interval-section">`) {
		t.Fatal("expected three collapsed settings groups")
	}
	if !strings.Contains(script, "bindHealthSwitchDependencies();") || !strings.Contains(css, ".health-settings-section[open]>summary") {
		t.Fatal("missing dependency binding or group style")
	}
}

func TestHealthControlProtocolAlignment(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{`class="health-control-grid"`, `class="health-control-row"`, `dnsProtocolBadge(c.protocol)`, `data-health-control=`} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
	for _, needle := range []string{"grid-template-columns:16px minmax(0,1fr) 56px 25px 25px;align-items:center", ".health-control-row .dns-protocol-badge{justify-content:flex-end", ".health-control-row .dns-protocol-do53{color:var(--dns-do53)}"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestAlwaysVisibleNumberSteppers(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{"function enhanceNumberFields(", "function observeNumberFields(", "input.stepUp():input.stepDown()", "new MutationObserver", `button.type='button'`, `new Event('change',{bubbles:true})`} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
	for _, needle := range []string{".number-stepper-controls{position:absolute", ".number-stepper-button{display:flex", "::-webkit-inner-spin-button", "-webkit-appearance:none"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestHealthControlEditor(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{`data-health-edit=`, `data-health-remove=`, `id="addHealthControl"`, `id="healthControlHost"`, `id="healthControlTLS"`, `id="healthControlProtocol"`, "function bindHealthControls()", "control_catalog:state.healthControlDraft"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestSmartHealthContextHelp(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{"const smartHealthHelp=", "smartHelp(label)", "smartHelp('Проверить компоненты')", "smartHelp('Адаптивные интервалы, секунды')", "smartHelp('Интервал, секунды')", "bindSmartHelp();bindDiagnosticOutside();theme()", "!card.contains(smartHelpAnchor)", "health-control-add-toolbar"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
	for _, needle := range []string{".smart-help-popup{position:fixed", ".smart-help-trigger:hover", ".health-control-add-toolbar+.muted-note"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestObservatoryFallbackHelp(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{"после истечения срока управления Xray самостоятельно вернётся к обычному расписанию", "Обычное расписание Xray применяется, когда адаптивный режим отключён или не управляет опросами"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing fallback help: %s", needle)
		}
	}
}

func TestGeneralHealthIntervalExplanation(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	start := strings.Index(script, `<details class="health-settings-section health-general-interval-section">`)
	if start < 0 {
		t.Fatal("missing general interval section")
	}
	section := script[start:]
	section = section[:strings.Index(section, "</details>")]
	for _, needle := range []string{"Обычный интервал Smart Health Monitor задаёт паузу между проверками компонентов", "Если адаптивное управление опросами отключено или недоступно", "Настройки → Observatory"} {
		if !strings.Contains(section, needle) {
			t.Errorf("missing general interval explanation: %s", needle)
		}
	}
}

func TestHealthSaveActionSpacing(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	if !strings.Contains(script, `class="form-actions health-save-actions"`) || !strings.Contains(css, ".health-save-actions{margin-top:30px}") || !strings.Contains(css, ".health-save-actions #saveHealthSettings{font-size:14px}") {
		t.Fatal("missing Smart Health save action spacing or typography")
	}
}

func TestDiagnosticFilterDropdown(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{"function diagnosticFilterMenu(", "function matchesDiagnosticFilter(", "function bindDiagnosticFilter(", `aria-haspopup="listbox"`, `role="option"`, "closeDiagnosticFilter(true)", "state.diagnosticFilter=option.dataset.diagnosticFilter"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
	if strings.Contains(script, `<select id="diagnosticFilter">`) {
		t.Fatal("native diagnostic filter remains")
	}
	for _, needle := range []string{".diagnostic-filter-options[hidden]", ".diagnostic-filter-trigger[aria-expanded=true] svg", "scrollbar-color:var(--soft) var(--surface2)", ".smart-diagnostic-list::-webkit-scrollbar-thumb"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestSmartHealthMechanismGroups(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	a := strings.Index(script, "func"+"tion healthSettingsCard(){")
	if a < 0 {
		t.Fatal("missing settings card")
	}
	card := strings.SplitN(script[a:], "\n", 2)[0]
	groups := strings.Split(card, `<section class="health-mechanism-group"`)
	if len(groups) != 4 {
		t.Fatal("expected three distinct mechanism groups")
	}
	for i, pair := range [][2]string{{"healthSwitch('healthEnabled'", "healthGeneralIntervals(s)"}, {"healthSwitch('healthWANEnabled'", "healthControlsEditor(s)"}, {"healthSwitch('healthAdaptiveEnabled'", "healthAdaptiveIntervals(s)"}} {
		if !strings.Contains(groups[i+1], pair[0]) || !strings.Contains(groups[i+1], pair[1]) {
			t.Fatalf("wrong parameters in group %d", i)
		}
	}
	if !strings.Contains(css, ".health-mechanism-group>.health-switch-row") {
		t.Fatal("missing group styling")
	}
}

func TestHealthCheckHelpInsideSharedFrame(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{`class="smart-health-action-help" role="group"`, `id="runHealthCheck">Проверить компоненты</button>'+smartHelp('Проверить компоненты')+'</span>`} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing shared action/help markup: %s", needle)
		}
	}
	for _, needle := range []string{".smart-health-action-help{display:inline-flex;align-items:center;gap:0;max-width:100%;border:1px solid var(--line)", ".smart-health-action-help>#runHealthCheck{border:0", ".smart-health-action-help>.smart-help-trigger{flex:0 0 15px;margin:0 12px 0 0}"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing shared frame style: %s", needle)
		}
	}
}

func TestLiveSubscriptionMonitor(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{"function networkMonitorBody()", "function pollNetworkMonitor()", "setInterval(pollNetworkMonitor,5000)", "last_downloaded_at", "next_due_at", "Следующий запуск планировщика", "Последнее успешное применение", "function bindMonitorRefresh()"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestMonitorAllProfileCards(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{"function monitorProfileCard(", "/v1/monitor/profiles", "Состояние профилей", "Ручное управление", "Встроенная подписка", "Средняя задержка доступных", "Без измерений / устарели", "Кандидат балансировщика", "Последнее измерение"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestSubscriptionHandoffMonitorMarkup(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{"Временный резерв", "Состояние резерва", "Успешных циклов нового пула", "Резервный маршрут", "data.handoff?.using_fallback", "Пропущено неподдерживаемых или некорректных ссылок"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %s", needle)
		}
	}
}

func TestPickerHidesMissingPickedAndPreservesExclusions(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	if strings.Contains(script, "missing('picked',p.missing_picked)") || strings.Contains(script, "(p.missing_picked||[]).concat") {
		t.Fatal("obsolete picked rows still shown or saved")
	}
	if !strings.Contains(script, "missing('excluded',p.missing_excluded)") || !strings.Contains(script, "(p.missing_excluded||[]).concat") {
		t.Fatal("explicit exclusions lost")
	}
	if !strings.Contains(script, "if(p.probing){observatoryPollTimer=") || !strings.Contains(script, "if(state.preview===p)updateObservatoryRows(p)") || !strings.Contains(script, "controllerForProbe") {
		t.Fatal("manual stream and background polling are not isolated")
	}
}

func TestCompactProfileMonitorCards(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	css := string(mustReadStatic(t, "app.css"))
	for _, needle := range []string{"monitorExpandedProfiles=new Set()", "monitorExpandedProfiles.has(p.id)", "data-monitor-profile", "aria-expanded", "monitorExpandAll", "monitorCollapseAll", "Развернуть все", "Свернуть все", "monitor-profile-reserve", "monitor-profile-expand", "open?'Свернуть':'Раскрыть'", "monitor-profile-details", "focus({preventScroll:true})", "window.scrollTo(0,scrollY)"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %q", needle)
		}
	}
	for _, needle := range []string{".monitor-profile-grid{display:grid", "align-items:start", ".monitor-subscription.is-expanded .monitor-profile-chevron", "@media(max-width:760px){.monitor-profile-grid{grid-template-columns:minmax(0,1fr)"} {
		if !strings.Contains(css, needle) {
			t.Errorf("missing CSS %q", needle)
		}
	}
}

func TestDashboardPreservesConnectionsOnReadFailure(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{"err.status=status", "const status=loginRedirect?401:r.status", "async function dashboardRead(path)", "err.status!==409", "hasLoadedDashboard", "if(!hasLoadedDashboard)", "generation!==loadDataGeneration", "if(busy&&retry<3)", "Показано последнее загруженное состояние", "state.preview=null;render();await loadData()"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %q", needle)
		}
	}
	if !strings.Contains(script, `(hidden?'':'<td><input type="checkbox" class="pick-node"`) {
		t.Fatal("filtered rows still contain inactive controls")
	}
}

func TestPickerRetainsAutomaticSelectionMode(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	for _, needle := range []string{"const mode=p.pick_mode==='manual'?'manual':'auto'", "pick_mode:mode,picked,excluded", "const picked=mode==='manual'?", "node.picked=checked;if(checked)node.excluded=false", "id=\"autoPickNodes\"", "Автовыбор серверов", "changePickMode('auto')", "p.nodes.forEach(n=>{n.picked=!n.excluded;})", "pickVisibleNodes(all.checked)", "excludeOfflineNodes(offline.checked)"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %q", needle)
		}
	}
	if strings.Contains(script, "auto_update_interval:interval,pick_mode:'manual'") {
		t.Fatal("settings save still forces manual selection")
	}
}

func TestHydraDedicatedLocalPortSettings(t *testing.T) {
	script := string(mustReadStatic(t, "app.js"))
	start := strings.Index(script, "function connectPage()")
	if start < 0 {
		t.Fatal("Hydra page missing")
	}
	end := strings.Index(script[start:], "function hydraPortError")
	if end < 0 {
		t.Fatal("Hydra port validation missing")
	}
	page := script[start : start+end]
	for _, needle := range []string{"hydraSharedForm", "data-hydra-profile", "readonly value", "Локальный адрес", "SOCKS5 отдельных подключений"} {
		if !strings.Contains(page, needle) {
			t.Errorf("Hydra missing %q", needle)
		}
	}
	if strings.Contains(page, "stats-grid") {
		t.Fatal("duplicate monitor statistics")
	}
	for _, needle := range []string{"function saveHydraPort", "hydraPortError(port,id)", "hydraSaving=true", "default_action:current.default_action||'direct'", "{id,port}"} {
		if !strings.Contains(script, needle) {
			t.Errorf("missing %q", needle)
		}
	}
}
