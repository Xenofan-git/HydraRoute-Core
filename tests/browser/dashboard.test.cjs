const assert = require('node:assert/strict');
const fs = require('node:fs');
const http = require('node:http');
const path = require('node:path');
const { after, before, test } = require('node:test');
const { chromium } = require('playwright');

const root = path.resolve(__dirname, '../..');
const staticDir = path.join(root, 'internal/ui/static');
let server;
let browser;
let baseURL;
let savedSelection;
let savedGeoDownloadChannel = {mode:"direct"};
let savedRouting;
let savedRefresh;
let savedObservatorySettings = { probe_interval_seconds: 120 };
let savedL7Settings = { enabled: false, http: true, tls: true, quic: true };
let savedHealthSettings = { enabled: true, wan_enabled: true, adaptive_enabled: true, control_ids: 'fixture', control_catalog: [{id:'fixture',name:'Test control',protocol:'HTTPS',host:'example.test'}], normal_seconds: 180, degraded_seconds: 60, proxies_seconds: 30, offline_seconds: 10, interval_seconds: 30, timeout_seconds: 4, fail_threshold: 2, recover_threshold: 2 };
let healthSnapshot = { status: 'healthy', checked_at: new Date().toISOString(), checks: [{ name: 'api', state: 'healthy', message: 'Local API is responding' }], metrics: {} };
let eventItems = [{ id: 1, time: new Date().toISOString(), level: 'info', component: 'api', type: 'started', message: 'HydraRoute Core API started' }];

const profiles = [{
  id: 'foreign', source_id: 'providerA', enabled: true,
  listen: '127.0.0.1', port: 16090, strategy: 'leastPing', dpi_bypass: {}, outbound_interface: '',
}, {
  id: 'torrent', source_id: 'providerB', enabled: true,
  listen: '127.0.0.1', port: 16091, strategy: 'random', dpi_bypass: {}, outbound_interface: '',
}];
const routing = {
  enabled: false, listen: '127.0.0.1', port: 16080,
  default_action: 'block', default_profile_id: '',
  rules: [{
    id: 'rule-1', name: 'Sample', enabled: true, match_type: 'domain',
    values: ['domain:old.example'], action: 'direct', profile_id: '',
  }, {
    id: 'rule-2', name: 'Second', enabled: true, match_type: 'domain',
    values: ['domain:second.example'], action: 'block', profile_id: '',
  }],
};
const preview = {
  profile_id: 'foreign', source_id: 'providerA', pick_mode: 'auto', auto_update_available: true, auto_update_enabled: false, auto_update_interval: 1440, filter_available: true, filter_keep: '', filter_exclude: '',
  nodes: [
    { name: 'Alpha', key: { source: 'providerA', name: 'Alpha', nth: 0 }, picked: true, excluded: false },
    { name: 'Beta', key: { source: 'providerA', name: 'Beta', nth: 0 }, picked: true, excluded: false },
  ],
  missing_picked: [{ source: 'providerA', name: 'Gone', nth: 0 }],
  missing_excluded: [],
};

function json(res, status, value) {
  res.writeHead(status, {
    'Content-Type': 'application/json; charset=utf-8',
    'Cache-Control': 'no-store',
  });
  res.end(JSON.stringify(value));
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    let body = '';
    req.setEncoding('utf8');
    req.on('data', chunk => { body += chunk; });
    req.on('end', () => {
      try { resolve(body ? JSON.parse(body) : {}); }
      catch (error) { reject(error); }
    });
    req.on('error', reject);
  });
}

before(async () => {
  server = http.createServer(async (req, res) => {
    const url = new URL(req.url, 'http://127.0.0.1');
    try {
      if (url.pathname === '/healthz') return json(res, 200, { status: 'ok' });
      if (url.pathname === '/v1/runtime') return json(res, 200, { running: false, configured: false });
      if (url.pathname === '/v1/health/monitor' && req.method === 'GET') return json(res, 200, healthSnapshot);
      if (url.pathname === '/v1/health/check' && req.method === 'POST') return json(res, 200, healthSnapshot);
      if (url.pathname === '/v1/health/settings' && req.method === 'GET') return json(res, 200, savedHealthSettings);
      if (url.pathname === '/v1/health/settings' && req.method === 'PUT') { savedHealthSettings = await readBody(req); return json(res, 200, savedHealthSettings); }
      if (url.pathname === '/v1/events' && req.method === 'GET') return json(res, 200, { events: eventItems.slice(-Number(url.searchParams.get('limit') || 50)) });
      if (url.pathname === '/v1/events' && req.method === 'DELETE') { eventItems = []; return json(res, 200, { status: 'cleared' }); }
      if (url.pathname === '/v1/events/stream' && req.method === 'GET') { res.writeHead(204); res.end(); return; }
      if (url.pathname === '/v1/profiles' && req.method === 'GET') return json(res, 200, { profiles });
      if (url.pathname === '/v1/profiles' && req.method === 'PUT') {
        const update = await readBody(req);
        const profile = profiles.find(item => item.id === update.id);
        if (!profile) return json(res, 404, { error: 'profile not found' });
        Object.assign(profile, update);
        savedSelection = update;
        return json(res, 200, { status: 'updated', profile_id: profile.id });
      }
      if (url.pathname === '/v1/interfaces' && req.method === 'GET') return json(res, 200, {
        default_interface: 'eth0', interfaces: [
          { name: 'wg0', category: 'VPN', up: true },
          { name: 'eth0', category: 'Интернет', up: true },
          { name: 'br0', category: 'Остальное', up: false },
        ],
      });
      if (url.pathname === '/v1/routing' && req.method === 'GET') return json(res, 200, { routing, configured: false });
      if (url.pathname === '/v1/refresh/status' && req.method === 'GET') return json(res, 200, savedRefresh || { enabled: false, interval_seconds: 86400, running: false, consecutive_failures: 0 });
      if (url.pathname === '/v1/refresh/status' && req.method === 'PUT') { savedRefresh = await readBody(req); return json(res, 200, { status: 'saved' }); }
      if (url.pathname === '/v1/profiles/preview' && req.method === 'POST') return json(res, 200, preview);
      if (url.pathname === '/v1/observatory/status' && req.method === 'GET') return json(res, 200, { available: false, statuses: {} });
      if (url.pathname === '/v1/observatory/settings' && req.method === 'GET') return json(res, 200, savedObservatorySettings);
      if (url.pathname === '/v1/observatory/settings' && req.method === 'PUT') { savedObservatorySettings = await readBody(req); return json(res, 200, { ...savedObservatorySettings, applies: 'prepared Xray configuration updated' }); }
      if (url.pathname === '/v1/geodata/status' && req.method === 'GET') return json(res, 200, { ready: true, assets: [{ name: 'geoip.dat', available: true, size: 3312784, sha256: 'a'.repeat(64) }, { name: 'geosite.dat', available: true, size: 7554929, sha256: 'b'.repeat(64) }] });
      if (url.pathname === '/v1/geodata/catalog' && req.method === 'GET') return json(res, 200, { sources: [] });
      if (url.pathname === '/v1/geodata/download-channel' && req.method === 'GET') return json(res, 200, savedGeoDownloadChannel);
      if (url.pathname === '/v1/geodata/download-channel' && req.method === 'PUT') { savedGeoDownloadChannel = await readBody(req); return json(res, 200, savedGeoDownloadChannel); }
      if (url.pathname === '/v1/watchlist/status' && req.method === 'GET') return json(res, 200, { ready: true, path: '/var/lib/hydraroute/state/watchlist.sock', targets: 3, keys: 178, partial: true, excluded_patterns: 12 });
      if (url.pathname === '/v1/l7/settings' && req.method === 'GET') return json(res, 200, savedL7Settings);
      if (url.pathname === '/v1/l7/settings' && req.method === 'PUT') { savedL7Settings = await readBody(req); return json(res, 200, savedL7Settings); }
      if (url.pathname === '/v1/profiles/ping' && req.method === 'GET') {
        const keys = preview.nodes.map(n => JSON.stringify(n.key));
        const at = Math.floor(Date.now() / 1000) + 1;
        res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache' });
        res.write('data: ' + JSON.stringify({ links: keys }) + '\n\n');
        res.write('data: ' + JSON.stringify({ link: keys[0], echo: { delay: 3 } }) + '\n\n');
        res.write('data: ' + JSON.stringify({ link: keys[1], echo: { delay: 5 } }) + '\n\n');
        res.write('data: ' + JSON.stringify({ link: keys[0], ping: { alive: false, delay: 0, at } }) + '\n\n');
        res.write('data: ' + JSON.stringify({ link: keys[1], ping: { alive: true, delay: 42, at } }) + '\n\n');
        res.end('data: ' + JSON.stringify({ done: true }) + '\n\n');
        return;
      }
      if (url.pathname === '/v1/routing/diagnostics' && req.method === 'POST') {
        const draft = await readBody(req);
        const rows=draft.rules||[], findings=[];
        for(let i=0;i<rows.length;i++)for(let j=i+1;j<rows.length;j++){
          const a=rows[i],b=rows[j];
          if(draft.enabled&&a.id==='diag-broad'&&b.id==='diag-narrow'&&a.enabled&&b.enabled&&!a.shared_disabled&&!b.shared_disabled)
            findings.push({earlier_id:a.id,later_id:b.id,earlier_position:i+1,later_position:j+1,kind:'shadowed',different_target:a.action!==b.action,covered_branches:1,total_branches:1});
        }
        const hasGeo=rows.some(r=>r.id==='diag-geo');
        return json(res,200,{state:draft.enabled?'checked':'disabled',checked_rules:rows.length,findings,geo_expanded:hasGeo?1:0,geo_unresolved:hasGeo?['geoip:missing']:[],geo_reasons:hasGeo?{'geoip:missing':'missing_or_empty'}:{}});
      }
      if (url.pathname === '/v1/routing' && req.method === 'PUT') {
        savedRouting = await readBody(req);
        Object.assign(routing, savedRouting);
        return json(res, 200, { status: 'saved' });
      }
      if (req.method !== 'GET') return json(res, 405, { error: 'method not allowed' });
      const asset = url.pathname === '/' ? 'index.html' : url.pathname === '/login' ? 'login.html' : url.pathname.slice(1);
      if (!['index.html', 'app.js', 'app.css', 'rule-diagnostics.js', 'rule-diagnostics.css', 'login.html', 'login.js', 'login.css'].includes(asset)) return json(res, 404, { error: 'not found' });
      const body = fs.readFileSync(path.join(staticDir, asset));
      const type = asset.endsWith('.js') ? 'text/javascript; charset=utf-8'
        : asset.endsWith('.css') ? 'text/css; charset=utf-8' : 'text/html; charset=utf-8';
      res.writeHead(200, {
        'Content-Type': type,
        'Cache-Control': 'no-store',
        'X-Content-Type-Options': 'nosniff',
        'X-Frame-Options': 'DENY',
        'Referrer-Policy': 'no-referrer',
        'Content-Security-Policy': "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'",
      });
      res.end(body);
    } catch (error) {
      json(res, 500, { error: error.message });
    }
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  baseURL = `http://127.0.0.1:${server.address().port}`;
  browser = await chromium.launch({ headless: true, ...(process.env.HRCORE_TEST_CHROMIUM ? {executablePath:process.env.HRCORE_TEST_CHROMIUM} : {}) });
});

after(async () => {
  if (browser) await browser.close();
  if (server) await new Promise(resolve => server.close(resolve));
});


test('Hydra displays local Watchlist readiness and partial coverage', async () => {
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="hydra"]').click();
    await page.locator('[data-hydra-section="geo"] > summary').click();
    await page.getByRole('heading', { name: 'Watchlist MATCH / DUMP' }).waitFor();
    await page.getByText('Активен', { exact: true }).waitFor();
    await page.getByText(/Исключено шаблонов: 12/).waitFor();
  } finally {
    await page.close();
  }
});

test('Hydra displays GeoIP and GeoSite asset readiness', async () => {
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="hydra"]').click();
    await page.locator('[data-hydra-section="geo"] > summary').click();
    await page.getByRole('heading', { name: 'GeoIP / GeoSite' }).waitFor();
    await page.getByText('Активные файлы', { exact: true }).waitFor();
    const installed=page.locator('#geoSources .geo-source-card').first();
    await installed.getByText('GeoIP.dat',{exact:true}).waitFor();
    await installed.getByText('GeoSite.dat',{exact:true}).waitFor();
    assert.match(await page.locator('.geo-summary').textContent(), /GeoIP .*GeoSite/);
  } finally {
    await page.close();
  }
});

test('Russian menu opens on Rules and rules can be reordered by dragging', async () => {
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    assert.deepEqual((await page.locator('.nav-item').allTextContents()).map(x => x.replace(/^[^\p{L}]+/u, '').trim()), ['Правила','Подключения','DNS','Hydra','Инфо','Настройки','Выход']);
    assert.equal(await page.locator('#pageTitle').textContent(), 'Правила');
    assert.equal(await page.locator('.rule-card[data-rule]').count(), 2);
    assert.equal(await page.locator('.rule-drag-handle').count(), 2);
  } finally { await page.close(); }
});

test('subscription modal supports select-all, manual node selection, filters and save', async () => {
  savedSelection = undefined;
  savedRefresh = undefined;
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="network"]').click();
    await page.locator('[data-connection-menu="foreign"]').click();
    await page.locator('.connection-card:has([data-connection-menu="foreign"]) [data-menu-servers]').click();
    await page.getByRole('heading', { name: 'Серверы: foreign' }).waitFor();
    assert.equal(await page.locator('.subscription-node-row').count(), 2);
    assert.equal(await page.locator('.pick-node:checked').count(), 2);
    await page.locator('#probeSubscription').click();
    await page.getByText('42 ms').waitFor();
    assert.match(await page.locator('.node-ping').nth(0).textContent(), /3 ms/);
    assert.match(await page.locator('.node-delay').nth(1).textContent(), /42 ms/);
    await page.locator('#excludeOffline').check();
    assert.equal(await page.locator('.pick-node').nth(0).isChecked(), false);
    assert.equal(await page.locator('.pick-node').nth(1).isChecked(), true);
    await page.locator('#subscriptionSearch').fill('Alpha');
    assert.equal(await page.locator('.subscription-node-row:visible').count(), 1);
    await page.locator('#subscriptionSearch').fill('');
    await page.locator('[data-sub-tab="filters"]').click();
    await page.locator('[data-filter-editor="filterInclude"]').fill('Beta');
    await page.locator('#applySubscriptionFilters').click();
    assert.equal(await page.locator('.subscription-node-row:visible').count(), 1);
    assert.equal(await page.locator('[data-drop-missing="picked:0"]').count(), 0);
    await page.locator('[data-sub-tab="update"]').click();
    await page.locator('#autoUpdateSubscription').check();
    await page.locator('#refreshHours').fill('24');
    await page.locator('#saveSubscription').click();
    await page.getByText('Настройки подписки сохранены и конфигурация применена').waitFor();
    assert.equal(savedSelection.pick_mode, 'manual');
    assert.deepEqual(savedSelection.picked, [{ source: 'providerA', name: 'Beta', nth: 0 }]);
    assert.deepEqual(savedSelection.excluded, [{ source: 'providerA', name: 'Alpha', nth: 0 }]);
    assert.equal(savedSelection.auto_update_enabled, true);
    assert.equal(savedSelection.auto_update_interval, 1440);
    assert.equal(savedSelection.filter_keep, 'Beta');
  } finally { await page.close(); }
});

test('subscription modal permits deliberately empty server pool', async () => {
  savedSelection = undefined;
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="network"]').click();
    await page.locator('[data-connection-menu="foreign"]').click();
    await page.locator('.connection-card:has([data-connection-menu="foreign"]) [data-menu-servers]').click();
    await page.locator('#pickAllNodes').uncheck();
    assert.equal(await page.locator('.pick-node:checked').count(), 0);
    await page.locator('#saveSubscription').click();
    await page.getByText('Настройки подписки сохранены').waitFor();
    assert.deepEqual(savedSelection.picked, []);
    assert.equal(savedSelection.pick_mode, 'manual');
  } finally { await page.close(); }
});

test('HRNeo navigation order and draggable routing rules are preserved', async () => {
  savedRouting = undefined;
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    const nav = await page.locator('.nav-list .nav-item').allTextContents();
    assert.deepEqual(nav.map(x => x.replace(/^[^\p{L}]+/u, '').trim()), ['Правила', 'Подключения', 'DNS', 'Hydra', 'Инфо', 'Настройки', 'Выход']);
    assert.equal(await page.locator('.nav-item[data-page="rules"]').getAttribute('class').then(v => v.includes('active')), true);
    assert.equal(await page.locator('.rule-card').count(), 2);
    await page.evaluate(() => {
      const source = document.querySelector('[data-drag-rule="0"]');
      const target = document.querySelector('.rule-card[data-rule="1"]');
      const dataTransfer = new DataTransfer();
      source.dispatchEvent(new DragEvent('dragstart', { bubbles: true, dataTransfer }));
      target.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer }));
      target.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer }));
      source.dispatchEvent(new DragEvent('dragend', { bubbles: true, dataTransfer }));
    });
    assert.equal((await page.locator('.rule-card').first().locator('.rules-comment').textContent()).trim(), 'Second');
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.deepEqual(savedRouting.rules.map(rule => rule.name), ['Second', 'Sample']);
  } finally {
    await page.close();
  }
});

test('routing editor splits CRLF, LF and comma-separated values before saving', async () => {
  savedRouting = undefined;
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="rules"]').click();
    await page.locator('[data-edit-rule="0"]').dispatchEvent('click');
    await page.locator('#ruleHostValues').fill('domain:one.example\r\ndomain:two.example,domain:three.example');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.deepEqual(savedRouting.rules[0].values, [
      'domain:one.example', 'domain:two.example', 'domain:three.example',
    ]);
  } finally {
    await page.close();
  }
});

test('L7 sniffing settings save the selected proxy-ingress protocols', async () => {
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('[data-page="settings"]').click();
    await page.getByRole('heading', { name: 'L7-анализ' }).waitFor();
    await page.locator('#l7Enabled').check();
    await page.locator('#l7HTTP').uncheck();
    await page.locator('#l7TLS').check();
    await page.locator('#l7QUIC').check();
    await page.locator('#saveL7Settings').click();
    await page.getByText('Настройки L7 сохранены').waitFor();
    assert.deepEqual(savedL7Settings, { enabled: true, http: false, tls: true, quic: true });
  } finally {
    await page.close();
  }
});

test('Observatory interval loads and persists through its settings API', async () => {
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('[data-page="settings"]').click();
    const interval = page.locator('#observatoryProbeInterval');
    await interval.waitFor();
    assert.equal(await interval.inputValue(), '120');
    await interval.fill('120');
    await page.locator('#saveObservatorySettings').click();
    await page.getByText('Интервал применён к конфигурации Xray').waitFor();
    assert.equal(savedObservatorySettings.probe_interval_seconds, 120);
  } finally {
    await page.close();
  }
});

test('connection settings persist independently per profile: DPI, balancing and outgoing interface', async () => {
  profiles.forEach(p => { p.strategy = p.id === 'torrent' ? 'random' : 'leastPing'; p.dpi_bypass = {}; p.outbound_interface = ''; });
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="network"]').click();
    const card = page.locator('.connection-card').filter({ hasText: 'foreign' });
    async function applyAndWaitForRender(change) {
      const previousCard = await card.elementHandle();
      try {
        await change();
        await page.getByText('Настройки подключения сохранены').waitFor();
        await page.waitForFunction(el => !el.isConnected, previousCard, {timeout:5000});
        if (await page.locator('#toastClose').isVisible()) await page.locator('#toastClose').click();
        await page.locator('#toast').waitFor({state:'hidden'});
      } finally { await previousCard.dispose(); }
    }
    await card.locator('[data-connection-menu]').click();
    await card.locator('[data-menu-dpi]').click();
    await page.getByText('Шумовой трафик').waitFor();
    await page.locator('.connection-option-panel [name="noise_traffic"]').check();
    await page.locator('.connection-option-panel [name="random_tls_fingerprint"]').check();
    await applyAndWaitForRender(() => page.locator('[data-option-save]').click());
    assert.deepEqual(profiles[0].dpi_bypass, { noise_traffic: true, tls_fragmentation: false, random_tls_fingerprint: true });
    assert.deepEqual(profiles[1].dpi_bypass, {});

    await card.locator('[data-connection-menu]').click();
    await card.locator('[data-menu-balance]').click();
    await applyAndWaitForRender(() => page.locator('.connection-option-panel [value="roundRobin"]').check());
    assert.equal(profiles[0].strategy, 'roundRobin');
    assert.equal(profiles[1].strategy, 'random');

    await card.locator('[data-connection-menu]').click();
    await card.locator('[data-menu-interface]').click();
    await page.getByText('wg0').waitFor();
    await applyAndWaitForRender(() => page.locator('[data-interface-value="wg0"]').click());
    assert.equal(profiles[0].outbound_interface, 'wg0');
    assert.equal(profiles[1].outbound_interface, '');
  } finally { await page.close(); }
});

test('Health Monitor settings persist and event journal is visible', async () => {
  const page = await browser.newPage();
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="network"]').click();
    await page.locator('[data-network-tab="smart-health"]').click();
    await page.getByRole('heading', { name: 'Настройки Smart Health Monitor' }).waitFor();
    await page.locator('.health-general-interval-section > summary').click();
    await page.locator('#healthInterval').fill('45');
    await page.locator('#healthTimeout').fill('3');
    await page.locator('#healthFailThreshold').fill('3');
    await page.locator('#healthRecoverThreshold').fill('2');
    await page.locator('#saveHealthSettings').click();
    await page.getByText('Настройки Health Monitor сохранены').waitFor();
    assert.deepEqual(savedHealthSettings, { enabled: true, wan_enabled: true, adaptive_enabled: true, control_ids: 'fixture', control_catalog: [{id:'fixture',name:'Test control',protocol:'HTTPS',host:'example.test'}], normal_seconds:180, degraded_seconds:60, proxies_seconds:30, offline_seconds:10, interval_seconds:45, timeout_seconds:3, fail_threshold:3, recover_threshold:2 });
    await page.locator('#toastClose').click();
    await page.locator('.nav-item[data-page="hydra"]').click();
    await page.locator('[data-hydra-section="journal"] > summary').click();
    await page.locator('#primaryEventJournal').waitFor();
    await page.getByText('HydraRoute Core API started').waitFor();
  } finally {
    await page.close();
  }
});

test('pasting a copied country flag into a filter immediately filters servers', async () => {
  const previous = preview.nodes.map(n => n.name);
  preview.nodes[0].name = 'NL Hysteria2 Amsterdam';
  preview.nodes[1].name = 'DE VLESS Berlin';
  const page = await browser.newPage({ permissions: ['clipboard-read', 'clipboard-write'] });
  try {
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="network"]').click();
    await page.locator('[data-connection-menu="foreign"]').click();
    await page.locator('.connection-card:has([data-connection-menu="foreign"]) [data-menu-servers]').click();
    await page.locator('[data-sub-tab="filters"]').click();
    await page.locator('.subscription-node-row .subscription-server-flag').first().click();
    assert.equal(await page.evaluate(() => navigator.clipboard.readText()), '🇳🇱');
    await page.locator('[data-filter-editor="filterInclude"]').click();
    await page.keyboard.press('ControlOrMeta+V');
    await page.locator('[data-filter-editor="filterInclude"] img.filter-inline-flag').waitFor();
    assert.equal(await page.locator('.subscription-table-wrap .subscription-node-row').count(), 1);
    assert.match(await page.locator('.subscription-node-row').first().textContent(), /Hysteria2/);
  } finally {
    await page.close();
    preview.nodes.forEach((n,i) => n.name = previous[i]);
  }
});

test('copying a country flag without Clipboard API uses the clipboard and filters servers', async () => {
  const previous = preview.nodes.map(n => n.name);
  preview.nodes[0].name = 'NL Hysteria2 Amsterdam';
  preview.nodes[1].name = 'DE VLESS Berlin';
  const page = await browser.newPage({ permissions: ['clipboard-read', 'clipboard-write'] });
  try {
    await page.addInitScript(() => { window.readFlagClipboard = navigator.clipboard.readText.bind(navigator.clipboard); Object.defineProperty(navigator,'clipboard',{value:undefined,configurable:true}); });
    await page.goto(baseURL);
    await page.getByText('API подключён').waitFor();
    await page.locator('.nav-item[data-page="network"]').click();
    await page.locator('[data-connection-menu="foreign"]').click();
    await page.locator('.connection-card:has([data-connection-menu="foreign"]) [data-menu-servers]').click();
    await page.locator('[data-sub-tab="filters"]').click();
    await page.locator('.subscription-node-row .subscription-server-flag').first().click();
    assert.equal(await page.evaluate(() => window.readFlagClipboard()), '🇳🇱');
    assert.equal(await page.locator('#toast').evaluate(el=>el.classList.contains('show')),false);
    await page.locator('[data-filter-editor="filterInclude"]').click();
    await page.keyboard.press('ControlOrMeta+V');
    await page.locator('[data-filter-editor="filterInclude"] img.filter-inline-flag').waitFor();
    assert.equal(await page.locator('.subscription-table-wrap .subscription-node-row').count(), 1);
    assert.match(await page.locator('.subscription-node-row').first().textContent(), /Hysteria2/);
  } finally {
    await page.close();
    preview.nodes.forEach((n,i) => n.name = previous[i]);
  }
});

test('automatic routing strategy is displayed, overridden and saved', {timeout: 25000}, async () => {
  const original = JSON.parse(JSON.stringify(routing));
  const previousSave = savedRouting;
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  try {
    Object.assign(routing, {enabled:true, domain_strategy:'', rules:[
      {id:'domain',name:'Domain',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'},
      {id:'ip',name:'IP',enabled:true,match_type:'ip',values:['192.0.2.0/24'],action:'block'}
    ]});
    await page.goto(baseURL);
    await page.locator('#routingStrategyEffective').waitFor();
    assert.equal(await page.locator('#routingStrategyMode').textContent(),'Автоматическая');
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'IPOnDemand');
    await page.getByText('Расширенные настройки',{exact:true}).click();
    await page.locator('#routingDomainStrategy').selectOption('AsIs');
    assert.equal(await page.locator('#routingStrategyMode').textContent(),'Ручная');
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'AsIs');
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.domain_strategy,'AsIs');
    await page.reload();
    await page.locator('#routingStrategyEffective').waitFor();
    assert.equal(await page.locator('#routingDomainStrategy').inputValue(),'AsIs');
    await page.locator('#routingDomainStrategy').selectOption('');
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'IPOnDemand');
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.domain_strategy,'');
    await page.reload();
    await page.locator('#routingStrategyEffective').waitFor();
    assert.equal(await page.locator('#routingStrategyMode').textContent(),'Автоматическая');
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'IPOnDemand');
    routing.rules[1].enabled=false;
    await page.reload();
    await page.locator('#routingStrategyEffective').waitFor();
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'AsIs');
  } finally {
    await page.close();
    for(const key of Object.keys(routing)) delete routing[key];
    Object.assign(routing,original);
    savedRouting=previousSave;
  }
});

test('routing inbound column distinguishes profile listener and common participation', async () => {
  const original = JSON.parse(JSON.stringify(routing));
  const page = await browser.newPage();
  try {
    Object.assign(routing, {enabled:true, listen:'127.0.0.1', port:16080, rules:[
      {id:'direct',name:'Direct',enabled:true,match_type:'domain',values:['domain:direct.test'],action:'direct'},
      {id:'profile',name:'Profile',enabled:true,match_type:'domain',values:['domain:profile.test'],action:'profile',profile_id:'foreign'},
      {id:'block',name:'Block',enabled:true,match_type:'domain',values:['domain:block.test'],action:'block'},
      {id:'missing',name:'Missing',enabled:true,match_type:'domain',values:['domain:missing.test'],action:'profile',profile_id:'missing'}
    ]});
    await page.goto(baseURL);
    await page.locator('.rules-endpoint').first().waitFor();
    assert.deepEqual(await page.locator('.rule-card[data-rule] .rules-common-inbound').allTextContents(),Array(4).fill('Общий SOCKS5 127.0.0.1:16080'));
    assert.equal(await page.locator('#routingDefaultRow .rules-common-inbound').textContent(),'Общий SOCKS5 127.0.0.1:16080');
    assert.deepEqual(await page.locator('.rule-card[data-rule] .rules-profile-inbound').allTextContents(),['SOCKS5 foreign 127.0.0.1:16090']);
    assert.deepEqual(await page.locator('.rule-card[data-rule] .rule-route-badge').allTextContents(),['DIRECT','foreign','BLOCKED','missing']);
    assert.match(await page.locator('tr[data-rule="3"] td').nth(4).textContent(),/не найден/);
    routing.enabled=false;
    await page.reload();
    await page.locator('.rules-endpoint').first().waitFor();
    assert.deepEqual(await page.locator('.rule-card[data-rule] .rules-common-inbound').allTextContents(),Array(4).fill('Общий SOCKS5 127.0.0.1:16080 выкл.'));
    assert.equal(await page.locator('#routingDefaultRow .rules-common-inbound').textContent(),'Общий SOCKS5 127.0.0.1:16080 выкл.');
    assert.deepEqual(await page.locator('.rule-card[data-rule] .rules-profile-inbound').allTextContents(),['SOCKS5 foreign 127.0.0.1:16090']);
  } finally {
    await page.close();
    for(const key of Object.keys(routing)) delete routing[key];
    Object.assign(routing,original);
  }
});

test('mixed rule operator preserves OR and saves native AND', async () => {
  const original=JSON.parse(JSON.stringify(routing));
  const previousSave=savedRouting;
  const page=await browser.newPage();
  page.setDefaultTimeout(5000);
  try {
    Object.assign(routing,{enabled:true,domain_strategy:'',rules:[
      {id:'mixed',name:'Mixed',enabled:true,match_type:'mixed',values:['domain:example.test','192.0.2.0/24'],action:'direct'}
    ]});
    await page.goto(baseURL);
    await page.locator('[data-edit-rule="0"]').click();
    assert.equal(await page.locator('#ruleMatchOperator').inputValue(),'or');
    await page.locator('#ruleMatchOperator').selectOption('and');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#toastClose').click();
    assert.match(await page.locator('.rules-destination').textContent(),/И/);
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.rules[0].match_operator,'and');
    assert.equal(savedRouting.rules[0].match_type,'mixed');
    assert.deepEqual(savedRouting.rules[0].values,['domain:example.test','192.0.2.0/24']);
    await page.reload();
    await page.locator('[data-edit-rule="0"]').click();
    assert.equal(await page.locator('#ruleMatchOperator').inputValue(),'and');
    await page.locator('#ruleHostValues').fill('domain:example.test');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.getByText('Для режима И добавьте доменные и IP-условия').waitFor();
    await page.locator('#toastClose').click();
    await page.locator('#ruleMatchOperator').selectOption('or');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#toastClose').click();
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.rules[0].match_type,'domain');
    assert.equal(savedRouting.rules[0].match_operator,'');
  } finally {
    await page.close();
    for(const key of Object.keys(routing))delete routing[key];
    Object.assign(routing,original);
    savedRouting=previousSave;
  }
});

test('rule editor displays named SOCKS5 and persists common participation independently', async () => {
  const original=JSON.parse(JSON.stringify(routing));
  const previousSave=savedRouting;
  const page=await browser.newPage();
  page.setDefaultTimeout(5000);
  try {
    Object.assign(routing,{enabled:true,domain_strategy:'',rules:[
      {id:'ip',name:'Profile IP',enabled:true,match_type:'ip',values:['192.0.2.0/24'],action:'profile',profile_id:'foreign'}
    ]});
    await page.goto(baseURL);
    await page.locator('[data-edit-rule="0"]').click();
    for(const selector of ['.rules-modal','#ruleGeoValues','#ruleHostValues','#ruleSourceIPs']){
      const style=await page.locator(selector).evaluate(el=>{const s=getComputedStyle(el),bar=getComputedStyle(el,'::-webkit-scrollbar');return {width:s.scrollbarWidth,color:s.scrollbarColor,legacyWidth:bar.width};});
      assert.equal(style.width,'thin');
      assert.notEqual(style.color,'auto');
      assert.equal(style.legacyWidth,'9px');
    }
    const pickerStyle=await page.locator('#chooseRuleGeo').evaluate(el=>({font:getComputedStyle(el).fontSize,display:getComputedStyle(el).display,plus:getComputedStyle(el,'::before').backgroundImage}));
    assert.equal(pickerStyle.font,'14px');
    assert.ok(['flex','inline-flex'].includes(pickerStyle.display));
    assert.match(pickerStyle.plus,/linear-gradient/);
    await page.route('**/v1/geodata/browse?*',route=>route.fulfill({json:{categories:[{tag:'sample',count:10}],total:1}}));
    await page.locator('#chooseRuleGeo').click();
    const geoFile=page.locator('#ruleGeoFile');
    assert.deepEqual(await geoFile.locator('option').allTextContents(),['GeoIP.dat','GeoSite.dat']);
    assert.deepEqual(await geoFile.locator('option').evaluateAll(els=>els.map(el=>el.value)),['geoip.dat','geosite.dat']);
    assert.equal(await page.locator('#ruleGeoTitle').textContent(),'Категории Geo баз');
    for(const sel of ['#ruleGeoFile','#ruleGeoSearch','#ruleGeoTags','#ruleGeoContent','#markRuleGeo','#clearRuleGeo','#cancelRuleGeo','#applyRuleGeo']){
      assert.equal(await page.locator(sel).evaluate(el=>getComputedStyle(el).fontSize),'13px',sel);
    }
    await page.locator('#ruleGeoSearch').focus();
    const focusStyle=await page.locator('#ruleGeoSearch').evaluate(el=>{
      const s=getComputedStyle(el),probe=document.createElement('span');
      probe.style.color='var(--accent)';el.parentElement.append(probe);
      const accent=getComputedStyle(probe).color;probe.remove();
      return {outline:s.outlineStyle,shadow:s.boxShadow,width:s.borderTopWidth,color:s.borderTopColor,accent};
    });
    assert.equal(focusStyle.outline,'none');
    assert.equal(focusStyle.shadow,'none');
    assert.equal(focusStyle.width,'1px');
    assert.equal(focusStyle.color,focusStyle.accent);
    assert.equal(await geoFile.evaluate(el=>getComputedStyle(el).appearance),'none');
    for(const sel of ['#ruleGeoTags','#ruleGeoContent']){
      assert.equal(await page.locator(sel).evaluate(el=>getComputedStyle(el).scrollbarWidth),'thin',sel);
    }
    await page.locator('#ruleGeoTags .rule-geo-tag button').waitFor();
    assert.equal(await page.locator('#ruleGeoTags .rule-geo-tag button').first().evaluate(el=>getComputedStyle(el).fontSize),'13px');
    assert.equal(await page.locator('#ruleGeoTags .rule-geo-tag small').first().evaluate(el=>getComputedStyle(el).fontSize),'11px');
    await geoFile.selectOption('geosite.dat');
    await page.locator('#closeRuleGeo').click();
    assert.equal(await page.locator('#ruleProfileInboundName').textContent(),'SOCKS5 foreign');
    assert.equal(await page.locator('#ruleProfileInboundAddress').textContent(),'127.0.0.1:16090');
    assert.equal(await page.locator('#ruleProfileInbound input').count(),0);
    assert.equal(await page.locator('#ruleSharedEnabled').isChecked(),true);
    assert.equal(await page.locator('#ruleEditorAction').inputValue(),'profile:foreign');
    assert.equal(await page.locator('#ruleProfileField').count(),0);
    assert.equal(await page.locator('.rules-inbound-box h3').count(),0);
    assert.equal(await page.locator('.rules-enabled-box #ruleEditorEnabled').count(),1);
    assert.equal(await page.locator('#ruleEditorAction').evaluate(el=>getComputedStyle(el).appearance),'none');
    await page.locator('#ruleEditorAction').selectOption('profile:torrent');
    assert.equal(await page.locator('#ruleProfileInboundName').textContent(),'SOCKS5 torrent');
    assert.equal(await page.locator('#ruleProfileInboundAddress').textContent(),'127.0.0.1:16091');
    for (const action of ['direct','block']) {
      await page.locator('#ruleEditorAction').selectOption(action);
      assert.equal(await page.locator('#ruleProfileInbound').isVisible(),false);
      assert.equal(await page.locator('#ruleSharedEnabled').isVisible(),true);
    }
    await page.locator('#ruleEditorAction').selectOption('profile:torrent');
    assert.equal(await page.locator('#ruleProfileInbound').isVisible(),true);
    await page.locator('#ruleSharedEnabled').uncheck();
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#toastClose').click();
    assert.equal(await page.locator('.rule-card[data-rule] .rules-common-inbound').count(),0);
    assert.equal(await page.locator('#routingDefaultRow .rules-common-inbound').count(),1);
    assert.match(await page.locator('.rule-card[data-rule] .rules-profile-inbound').textContent(),/SOCKS5 torrent.*16091/);
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'AsIs');
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.rules[0].shared_disabled,true);
    assert.equal(savedRouting.rules[0].enabled,true);
    assert.equal(savedRouting.rules[0].profile_id,'torrent');
    await page.reload();
    await page.locator('[data-edit-rule="0"]').click();
    assert.equal(await page.locator('#ruleSharedEnabled').isChecked(),false);
    await page.locator('#ruleSharedEnabled').check();
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#toastClose').click();
    assert.equal(await page.locator('.rule-card[data-rule] .rules-common-inbound').count(),1);
    assert.equal(await page.locator('#routingDefaultRow .rules-common-inbound').count(),1);
    assert.equal(await page.locator('#routingStrategyEffective').textContent(),'IPOnDemand');
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.rules[0].shared_disabled,false);
  } finally {
    await page.close();
    for(const key of Object.keys(routing))delete routing[key];
    Object.assign(routing,original);
    savedRouting=previousSave;
  }
});

test('optional transport conditions validate, save and reload without changing legacy rules', async () => {
  const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
  const page=await browser.newPage();
  page.setDefaultTimeout(5000);
  try {
    Object.assign(routing,{enabled:true,domain_strategy:'',rules:[
      {id:'transport-edit',name:'Transport edit',enabled:true,match_type:'domain',values:['domain:example.test'],action:'block'}
    ]});
    await page.goto(baseURL);
    await page.locator('[data-edit-rule="0"]').click();
    assert.equal(await page.locator('.rules-transport-box').getAttribute('open'),null);
    await page.locator('.rules-transport-box summary').click();
    assert.equal(await page.locator('#ruleDestinationPorts').inputValue(),'');
    assert.equal(await page.locator('#ruleNetwork').inputValue(),'');
    await page.locator('#ruleDestinationPorts').fill('65536');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.getByText('Укажите порты от 1 до 65535 или диапазоны через запятую').waitFor();
    await page.locator('#toastClose').click();
    await page.locator('#ruleDestinationPorts').fill('80, 443, 8000 - 8100');
    await page.locator('#ruleNetwork').selectOption('tcp');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#toastClose').click();
    assert.match(await page.locator('.rules-transport-summary').textContent(),/80,443,8000-8100.*TCP/);
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.rules[0].destination_ports,'80,443,8000-8100');
    assert.equal(savedRouting.rules[0].network,'tcp');
    assert.deepEqual(savedRouting.rules[0].values,['domain:example.test']);
    await page.reload();
    await page.locator('[data-edit-rule="0"]').click();
    assert.equal(await page.locator('#ruleDestinationPorts').inputValue(),'80,443,8000-8100');
    assert.equal(await page.locator('#ruleNetwork').inputValue(),'tcp');
    await page.locator('#ruleHostValues').fill('');
    await page.locator('#ruleDestinationPorts').fill('53');
    await page.locator('#ruleNetwork').selectOption('udp');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.locator('#toastClose').click();
    await page.locator('#saveRouting').click();
    await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
    assert.equal(savedRouting.rules[0].match_type,'transport');
    assert.deepEqual(savedRouting.rules[0].values,[]);
    assert.equal(savedRouting.rules[0].network,'udp');
    assert.equal(savedRouting.rules[0].destination_ports,'53');
    await page.reload();
    await page.locator('[data-edit-rule="0"]').click();
    await page.locator('#ruleDestinationPorts').fill('');
    await page.locator('#ruleNetwork').selectOption('');
    await page.locator('#ruleEditorForm button[type="submit"]').click();
    await page.getByText('Добавьте хотя бы одно условие').waitFor();
  } finally {
    await page.close();
    for(const key of Object.keys(routing))delete routing[key];
    Object.assign(routing,original);
    savedRouting=previousSave;
  }
});

test('source IP and port conditions validate and persist', async () => {
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();
 page.setDefaultTimeout(5000);
 try {
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[
   {id:'source-edit',name:'Source edit',enabled:true,match_type:'domain',values:['domain:example.test'],action:'block'}
  ]});
  await page.goto(baseURL);
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('.rules-transport-box summary').click();
  await page.locator('#ruleSourceIPs').fill('192.0.2.256');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.getByText('Укажите корректные IP или CIDR источника').waitFor();
  await page.locator('#toastClose').click();
  await page.locator('#ruleSourceIPs').fill('127.0.0.1\n192.0.2.0/24,2001:db8::/32');
  await page.locator('#ruleSourcePorts').fill('9000-8000');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.getByText('Укажите порты от 1 до 65535 или диапазоны через запятую').waitFor();
  await page.locator('#toastClose').click();
  await page.locator('#ruleSourcePorts').fill('1024, 3000 - 4000');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.locator('#toastClose').click();
  assert.match(await page.locator('.rules-transport-summary').textContent(),/Источник: 127\.0\.0\.1.*2001:db8::\/32.*1024,3000-4000/);
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.deepEqual(savedRouting.rules[0].source_ips,['127.0.0.1','192.0.2.0/24','2001:db8::/32']);
  assert.equal(savedRouting.rules[0].source_ports,'1024,3000-4000');
  await page.reload();
  await page.locator('[data-edit-rule="0"]').click();
  assert.equal(await page.locator('#ruleSourceIPs').inputValue(),'127.0.0.1\n192.0.2.0/24\n2001:db8::/32');
  assert.equal(await page.locator('#ruleSourcePorts').inputValue(),'1024,3000-4000');
  await page.locator('#ruleHostValues').fill('');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.locator('#toastClose').click();
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.equal(savedRouting.rules[0].match_type,'transport');
  assert.deepEqual(savedRouting.rules[0].values,[]);
  await page.reload();
  assert.equal(await page.locator('#routingStrategyEffective').textContent(),'AsIs');
 } finally {
  await page.close();
  for(const key of Object.keys(routing))delete routing[key];
  Object.assign(routing,original);
  savedRouting=previousSave;
 }
});

test('L7 conditions require enabled sniffing and compatible transport', async () => {
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting,previousL7={...savedL7Settings};
 const page=await browser.newPage();
 page.setDefaultTimeout(5000);
 try {
  savedL7Settings={enabled:false,http:true,tls:true,quic:true};
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[
   {id:'l7-edit',name:'L7 edit',enabled:true,match_type:'domain',values:['domain:example.test'],action:'block'}
  ]});
  await page.goto(baseURL);
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('.rules-transport-box summary').click();
  await page.locator('input[name="protocols"][value="quic"]').check();
  await page.locator('#ruleNetwork').selectOption('tcp');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.getByText('HTTP и TLS требуют TCP, QUIC требует UDP').waitFor();
  await page.locator('#toastClose').click();
  await page.locator('#ruleNetwork').selectOption('udp');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.getByText('Включите выбранные протоколы в L7-анализе во вкладке Hydra').waitFor();
  savedL7Settings={enabled:true,http:true,tls:true,quic:true};
  await page.reload();
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('.rules-transport-box summary').click();
  await page.locator('input[name="protocols"][value="quic"]').check();
  await page.locator('#ruleNetwork').selectOption('udp');
  await page.locator('#ruleHostValues').fill('');
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.locator('#toastClose').click();
  assert.match(await page.locator('.rules-transport-summary').textContent(),/UDP.*L7: QUIC/);
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.deepEqual(savedRouting.rules[0].protocols,['quic']);
  assert.equal(savedRouting.rules[0].match_type,'transport');
  await page.reload();
  await page.locator('[data-edit-rule="0"]').click();
  assert.equal(await page.locator('input[name="protocols"][value="quic"]').isChecked(),true);
  await page.locator('input[name="protocols"][value="quic"]').uncheck();
  await page.locator('#ruleNetwork').selectOption('');
  await page.locator('input[name="protocols"][value="http"]').check();
  await page.locator('input[name="protocols"][value="tls"]').check();
  await page.locator('#ruleEditorForm button[type="submit"]').click();
  await page.locator('#toastClose').click();
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.deepEqual(savedRouting.rules[0].protocols,['http','tls']);
 } finally {
  await page.close();
  for(const key of Object.keys(routing))delete routing[key];
  Object.assign(routing,original);savedRouting=previousSave;savedL7Settings=previousL7;
 }
});

test('fixed catch-all row edits only the shared default and survives reordering', async () => {
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();
 page.setDefaultTimeout(5000);
 try {
  Object.assign(routing,{enabled:true,default_action:'block',default_profile_id:'',domain_strategy:'',rules:[
   {id:'first',name:'First',enabled:true,match_type:'domain',values:['domain:first.test'],action:'direct'},
   {id:'second',name:'Second',enabled:true,match_type:'domain',values:['domain:second.test'],action:'block'}
  ]});
  await page.goto(baseURL);
  await page.locator('#routingDefaultRow').waitFor();
  const fallback=page.locator('#routingDefaultRow'),target=page.locator('#routingDefaultTarget');
  assert.equal(await target.inputValue(),'block');
  assert.equal(await fallback.locator('.rules-profile-inbound').count(),0);
  assert.match(await fallback.locator('.rules-common-inbound').innerText(),/127[.]0[.]0[.]1:16080/);
  assert.equal(await fallback.locator('button:not(#routingDefaultTrigger):not(.rules-default-option), [draggable=true], [role=switch]').count(),0);
  assert.equal(await page.locator('.rules-table tr').last().getAttribute('id'),'routingDefaultRow');
  assert.equal(await page.locator('.rule-card[data-rule]').count(),2);
  assert.equal(await page.locator('.rules-table-count').innerText(),'3');
  const trigger=page.locator('#routingDefaultTrigger'),menu=page.locator('#routingDefaultMenu');
  await trigger.click();
  await menu.waitFor();
  const centered=await menu.locator('[role=option]').first().evaluate(el=>getComputedStyle(el).textAlign);
  assert.equal(centered,'center');
  await page.keyboard.press('Escape');
  assert.equal(await menu.isVisible(),false);
  await trigger.click();
  await menu.locator('[data-value="profile:foreign"]').click();
  assert.match(await fallback.locator('.rules-profile-inbound').innerText(),/SOCKS5 foreign.*127[.]0[.]0[.]1:16090/s);
  for(const selector of ['.rule-card .rules-common-inbound','#routingDefaultInbound .rules-common-inbound','#routingDefaultInbound .rules-profile-inbound']){
   const el=page.locator(selector).first();
   assert.equal(await el.evaluate(e=>getComputedStyle(e).fontSize),'13px',selector);
   assert.equal(await el.locator('.muted').evaluate(e=>getComputedStyle(e).fontSize),'12px',selector);
  }

  for(const theme of ['dark','light']){
   const colors=await page.locator('#routingDefaultInbound').evaluate((el,theme)=>{
    document.documentElement.dataset.theme=theme;
    const probe=document.createElement('span');el.append(probe);
    probe.style.color='var(--accent)';const accent=getComputedStyle(probe).color;
    probe.style.color='var(--muted)';const muted=getComputedStyle(probe).color;probe.remove();
    return {profile:getComputedStyle(el.querySelector('.rules-profile-inbound .muted')).color,shared:getComputedStyle(el.querySelector('.rules-common-inbound .muted')).color,accent,muted};
   },theme);
   assert.equal(colors.profile,colors.accent);assert.equal(colors.shared,colors.muted);assert.notEqual(colors.profile,colors.shared);
  }
  assert.match(await fallback.locator('.rules-common-inbound').innerText(),/127[.]0[.]0[.]1:16080/);
  await page.getByText('Маршрут по умолчанию изменён').waitFor();
  await page.locator('#toastClose').click();
  await page.evaluate(() => {
    const src=document.querySelector('[data-drag-rule="0"]'),dst=document.querySelector('[data-rule="1"]'),dt=new DataTransfer();
    src.dispatchEvent(new DragEvent('dragstart',{bubbles:true,dataTransfer:dt}));
    dst.dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:dt}));
    src.dispatchEvent(new DragEvent('dragend',{bubbles:true,dataTransfer:dt}));
  });
  assert.equal(await target.inputValue(),'profile:foreign');
  assert.equal(await page.locator('.rules-table tr').last().getAttribute('id'),'routingDefaultRow');
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.equal(savedRouting.default_action,'profile');
  assert.equal(savedRouting.default_profile_id,'foreign');
  assert.deepEqual(savedRouting.rules.map(r=>r.id),['second','first']);
  await page.reload();
  assert.equal(await target.inputValue(),'profile:foreign');
  assert.match(await fallback.locator('.rules-profile-inbound').innerText(),/16090/);
  await trigger.click();
  await menu.locator('[data-value="profile:torrent"]').click();
  assert.match(await fallback.locator('.rules-profile-inbound').innerText(),/SOCKS5 torrent.*16091/s);
  await page.locator('#toastClose').click();
  await trigger.click();
  await menu.locator('[data-value="direct"]').click();
  assert.equal(await fallback.locator('.rules-profile-inbound').count(),0);
  await page.locator('#toastClose').click();
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.equal(savedRouting.default_action,'direct');
  assert.equal(savedRouting.default_profile_id,'');
  await page.reload();
  assert.equal(await target.inputValue(),'direct');
  await trigger.click();
  await menu.locator('[data-value="block"]').click();
  await page.locator('#toastClose').click();
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.equal(savedRouting.default_action,'block');
  assert.equal(savedRouting.default_profile_id,'');
  routing.rules=[];routing.enabled=false;
  await page.reload();
  await fallback.waitFor();
  assert.equal(await page.locator('.rule-card[data-rule]').count(),0);
  assert.equal(await page.locator('.rules-table tr').last().getAttribute('id'),'routingDefaultRow');
  assert.match(await fallback.locator('.rules-default-inbound').textContent(),/выкл\./);
  routing.default_action='profile';routing.default_profile_id='missing';
  await page.reload();
  await fallback.waitFor();
  assert.equal(await target.inputValue(),'profile:missing');
  assert.match(await target.locator('option:checked').textContent(),/не найдено/);
  assert.equal(await fallback.locator('.rules-profile-inbound').count(),0);
 } finally {
  await page.close();
  for(const key of Object.keys(routing))delete routing[key];
  Object.assign(routing,original);savedRouting=previousSave;
 }
});

test('rule diagnostics marks draft conflicts and invalidates after reorder', async () => {
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();
 page.setDefaultTimeout(6000);
 try {
  Object.assign(routing,{enabled:true,default_action:'block',default_profile_id:'',rules:[
   {id:'diag-broad',name:'Broad',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'},
   {id:'diag-narrow',name:'Narrow',enabled:true,match_type:'domain',values:['full:a.example.test'],action:'block'}
  ]});
  await page.goto(baseURL);
  await page.locator('[data-rule="1"] .rule-diag-marker').waitFor();
  assert.match(await page.locator('#ruleDiagnosticsButton').textContent(),/\(1\)/);
  const marker=page.locator('[data-rule="1"] .rule-diag-marker');
  assert.equal(await marker.getAttribute('title'),null);
  await marker.hover();
  await page.locator('#smartHelpPopup').getByText('Перекрытие условий: 1. Нажмите для подробностей.',{exact:true}).waitFor();
  await marker.click();
  const dialog=page.locator('#ruleDiagnosticsDialog');
  await dialog.getByText('Полное перекрытие').waitFor();
  assert.match(await dialog.textContent(),/Broad.*DIRECT.*Narrow.*BLOCKED/s);
  assert.equal(await dialog.evaluate(el=>getComputedStyle(el).scrollbarWidth),'thin');
  await dialog.getByRole('button',{name:'Закрыть',exact:true}).click();
  await dialog.waitFor({state:'detached'});
  await page.evaluate(()=>{
   const src=document.querySelector('[data-drag-rule="0"]'),dst=document.querySelector('[data-rule="1"]'),dt=new DataTransfer();
   src.dispatchEvent(new DragEvent('dragstart',{bubbles:true,dataTransfer:dt}));
   dst.dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:dt}));
   src.dispatchEvent(new DragEvent('dragend',{bubbles:true,dataTransfer:dt}));
  });
  await page.locator('#ruleDiagnosticsButton').click();
  await dialog.getByText('Перекрытий не выявлено').waitFor();
  assert.equal(await page.locator('.rule-diag-marker').count(),0);
  assert.deepEqual(routing.rules.map(r=>r.id),['diag-broad','diag-narrow']);
  assert.equal(savedRouting,previousSave);
 }finally{
  await page.close();
  for(const key of Object.keys(routing))delete routing[key];
  Object.assign(routing,original);savedRouting=previousSave;
 }
});

test('rule diagnostics discloses expanded and unresolved geodata', async () => {
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();
 page.setDefaultTimeout(6000);
 try {
  Object.assign(routing,{enabled:true,default_action:'block',default_profile_id:'',rules:[
   {id:'diag-geo',name:'Geo',enabled:true,match_type:'domain',values:['geosite:test'],action:'direct'},
   {id:'diag-missing',name:'Missing',enabled:true,match_type:'ip',values:['geoip:missing'],action:'block'}
  ]});
  await page.goto(baseURL);
  await page.locator('#ruleDiagnosticsButton').click();
  const dialog=page.locator('#ruleDiagnosticsDialog');
  await dialog.getByText('Проверка неполная',{exact:true}).waitFor();
  await dialog.getByText('Раскрыто геокатегорий: 1 из 2',{exact:true}).waitFor();
  await dialog.getByText('Не проверены по содержимому: 1',{exact:true}).click();
  await dialog.getByText('geoip:missing — Категория отсутствует или пуста',{exact:true}).waitFor();
  assert.equal(await page.locator('.rule-diag-marker').count(),0);
  assert.equal(savedRouting,previousSave);
 } finally {
  await page.close();
  for(const key of Object.keys(routing))delete routing[key];
  Object.assign(routing,original);savedRouting=previousSave;
 }
});

test('rules toolbar keeps add on left and styles strategy selector', async () => {
 const page=await browser.newPage({viewport:{width:1440,height:900}});
 try {
  await page.goto(baseURL);
  const add=page.locator('#addRuleButton'),toolbar=page.locator('.rules-toolbar');
  await add.waitFor();
  assert.equal(await toolbar.locator('#addRuleButton').count(),1);
  assert.equal(await page.locator('.rules-table-heading #addRuleButton').count(),0);
  assert.equal(await add.textContent(),'Добавить правило');
  assert.equal(await add.evaluate(el=>getComputedStyle(el).borderTopStyle),'dashed');
  const left=await add.boundingBox(),right=await page.locator('#exportRules').boundingBox();
  assert.ok(left.x+left.width<right.x);
  assert.ok(Math.abs(left.y-right.y)<5);
  const selector=page.locator('#routingDomainStrategy');
  await selector.evaluate(el=>{el.closest('details').open=true;});
  const css=await selector.evaluate(el=>{const s=getComputedStyle(el);return {appearance:s.appearance,radius:s.borderRadius,bg:s.backgroundColor,arrow:s.backgroundImage};});
  assert.equal(css.appearance,'none');
  assert.equal(css.radius,'8px');
  assert.notEqual(css.bg,'rgba(0, 0, 0, 0)');
  assert.match(css.arrow,/data:image/);
  await add.click();
  await page.locator('.rules-modal').waitFor();
 } finally {await page.close();}
});

test('additional GeoData picker shows installed files only and retains both category identities', async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 const ip='hr-geoip-RU-Block-'+'a'.repeat(64)+'.dat',site='hr-geosite-RU-Block-'+'b'.repeat(64)+'.dat';
 try{
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[{id:'multi',name:'Multi',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'}]});
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,extra_install_ready:true,assets:[{name:'geoip.dat',available:true},{name:'geosite.dat',available:true}],extra_assets:[{name:ip,source:'RU-Block',kind:'geoip',sha256:'a'.repeat(64),available:true},{name:site,source:'RU-Block',kind:'geosite',sha256:'b'.repeat(64),available:true},{name:'not-installed.dat',source:'Hidden',kind:'geoip',available:false}]}}));
  await page.route('**/v1/geodata/catalog',r=>r.fulfill({json:{sources:[{name:'Catalog-only',geoip_url:'https://example.test/file.dat'}]}}));
  await page.route('**/v1/geodata/browse?*',r=>r.fulfill({json:{categories:[{tag:'same',count:1}],total:1}}));
  await page.goto(baseURL);
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('#chooseRuleGeo').click();
  const select=page.locator('#ruleGeoFile');
  assert.deepEqual(await select.locator('option').evaluateAll(els=>els.map(el=>el.value)),['geoip.dat','geosite.dat',ip,site]);
  for(const [file,value] of [[ip,'ext-ip:'+ip+':same'],[site,'ext:'+site+':same']]){
   await select.selectOption(file);
   await page.locator('#ruleGeoTags input[data-tag="'+value+'"]').check();
  }
  await page.locator('#applyRuleGeo').click();
  const vals=await page.locator('#ruleGeoValues').inputValue();
  assert.ok(vals.includes('ext-ip:'+ip+':same'));
  assert.ok(vals.includes('ext:'+site+':same'));
  await page.locator('#ruleEditorForm button[type=submit]').click();
  await page.locator('#toastClose').click();
  await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.equal(savedRouting.rules[0].match_type,'mixed');
  assert.ok(savedRouting.rules[0].values.includes('ext-ip:'+ip+':same'));
  assert.ok(savedRouting.rules[0].values.includes('ext:'+site+':same'));
 }finally{await page.close();for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('large GeoData category catalog renders bounded pages and searches the complete catalog', async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 const categories=Array.from({length:1000},(_,i)=>({tag:'group-'+String(i).padStart(4,'0'),count:i+1}));
 let catalogReads=0;
 try{
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[{id:'catalog-test',name:'Catalog test',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'}]});
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,assets:[{name:'geosite.dat',available:true}],extra_assets:[]}}));
  await page.route('**/v1/geodata/browse?*',r=>{
   catalogReads++;
   return r.fulfill({json:{categories,total:categories.length}});
  });
  await page.goto(baseURL);
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('#chooseRuleGeo').click();
  const rows=page.locator('#ruleGeoTags .rule-geo-tag'),search=page.locator('#ruleGeoSearch');
  await rows.nth(199).waitFor();
  assert.equal(await rows.count(),200);
  assert.equal(await page.locator('#ruleGeoTags [data-category-page="prev"]').isDisabled(),true);
  await page.locator('#ruleGeoTags input[data-tag="geosite:group-0000"]').check();
  await page.locator('#ruleGeoTags [data-category-page="next"]').click();
  assert.equal(await rows.count(),200);
  await page.locator('#ruleGeoTags input[data-tag="geosite:group-0200"]').check();
  await search.fill('group-0999');
  assert.equal(await rows.count(),1);
  assert.equal(await page.locator('#ruleGeoTags [data-category-page]').count(),0);
  await page.locator('#ruleGeoTags input[data-tag="geosite:group-0999"]').check();
  await search.fill('');
  assert.equal(await rows.count(),200);
  assert.equal(await page.locator('#ruleGeoTags input[data-tag="geosite:group-0000"]').isChecked(),true);
  await page.locator('#ruleGeoTags [data-category-page="next"]').click();
  assert.equal(await page.locator('#ruleGeoTags input[data-tag="geosite:group-0200"]').isChecked(),true);
  assert.equal(catalogReads,1);
  assert.equal(await page.locator('#ruleGeoSelected .rule-geo-chip').count(),3);
  await page.locator('#cancelRuleGeo').click();
  assert.equal(await page.locator('#ruleGeoValues').inputValue(),'');
 }finally{await page.close();for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('GeoData picker reuses successful catalogs only within the open dialog', async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 const reads={ip:0,site:0,preview:0};
 try{
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[{id:'cache-test',name:'Cache test',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'}]});
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,assets:[{name:'geoip.dat',available:true},{name:'geosite.dat',available:true}],extra_assets:[]}}));
  await page.route('**/v1/geodata/browse?*',r=>{
   const params=new URL(r.request().url()).searchParams;
   if(params.get('tag')){
    reads.preview++;
    return r.fulfill({json:{items:['192.0.2.0/24'],total:1}});
   }
   if(params.get('file')==='geoip.dat'){
    reads.ip++;
    return r.fulfill({json:{categories:[{tag:'ip-only',count:1}],total:1}});
   }
   reads.site++;
   if(reads.site===1)return r.fulfill({status:503,json:{error:'temporary unavailable'}});
   return r.fulfill({json:{categories:[{tag:'site-only',count:1}],total:1}});
  });
  await page.goto(baseURL);
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('#chooseRuleGeo').click();
  const select=page.locator('#ruleGeoFile');
  const ip=page.locator('#ruleGeoTags button[data-view-tag="ip-only"]');
  const site=page.locator('#ruleGeoTags button[data-view-tag="site-only"]');
  await ip.waitFor();
  await page.locator('#ruleGeoTags input[data-tag="geoip:ip-only"]').check();
  await select.selectOption('geosite.dat');
  await page.getByText('Не удалось прочитать базу:',{exact:false}).waitFor();
  await select.selectOption('geoip.dat');
  await ip.waitFor();
  assert.equal(reads.ip,1);
  assert.equal(await page.locator('#ruleGeoTags input[data-tag="geoip:ip-only"]').isChecked(),true);
  await select.selectOption('geosite.dat');
  await site.waitFor();
  assert.equal(reads.site,2);
  await select.selectOption('geoip.dat');
  await ip.waitFor();
  await select.selectOption('geosite.dat');
  await site.waitFor();
  assert.equal(reads.site,2);
  await select.selectOption('geoip.dat');
  await ip.waitFor();
  assert.equal(reads.ip,1);
  for(let i=1;i<=2;i++){
   await ip.click();
   await page.locator('#ruleGeoContent pre').waitFor();
   assert.equal(reads.preview,i);
  }
  await page.locator('#cancelRuleGeo').click();
  await page.locator('#chooseRuleGeo').click();
  await ip.waitFor();
  assert.equal(reads.ip,2);
  assert.equal(await page.locator('#ruleGeoTags input[data-tag="geoip:ip-only"]').isChecked(),false);
 }finally{await page.close();for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('GeoData picker retries failed catalog and preview without discarding selections', async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 let catalogs=0,previews=0;
 try{
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[{id:'retry-test',name:'Retry test',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'}]});
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,assets:[{name:'geoip.dat',available:true},{name:'geosite.dat',available:true}],extra_assets:[]}}));
  await page.route('**/v1/geodata/browse?*',r=>{
   const params=new URL(r.request().url()).searchParams;
   if(params.get('tag')){
    previews++;
    if(previews===1)return r.fulfill({status:503,json:{error:'preview temporarily unavailable'}});
    return r.fulfill({json:{items:['192.0.2.0/24'],total:1}});
   }
   if(params.get('file')==='geoip.dat')return r.fulfill({json:{categories:[{tag:'test-ip',count:1}],total:1}});
   catalogs++;
   if(catalogs===1)return r.fulfill({status:503,json:{error:'catalog temporarily unavailable'}});
   return r.fulfill({json:{categories:[{tag:'test-site',count:1}],total:1}});
  });
  await page.goto(baseURL);
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('#chooseRuleGeo').click();
  await page.locator('#ruleGeoTags input[data-tag="geoip:test-ip"]').check();
  await page.locator('#ruleGeoTags button[data-view-tag="test-ip"]').click();
  await page.locator('#ruleGeoRetryPreview').waitFor();
  assert.equal(await page.locator('#ruleGeoContent').getAttribute('aria-busy'),'false');
  await page.locator('#ruleGeoRetryPreview').click();
  await page.locator('#ruleGeoContent pre').waitFor();
  assert.equal(previews,2);
  assert.equal(await page.locator('#ruleGeoTags input[data-tag="geoip:test-ip"]').isChecked(),true);
  await page.locator('#ruleGeoFile').selectOption('geosite.dat');
  await page.locator('#ruleGeoRetryCatalog').waitFor();
  assert.equal(await page.locator('#markRuleGeo').isDisabled(),true);
  assert.match(await page.locator('#ruleGeoTags').innerText(),/Список категорий недоступен/);
  await page.locator('#ruleGeoRetryCatalog').click();
  await page.locator('#ruleGeoTags input[data-tag="geosite:test-site"]').check();
  assert.equal(catalogs,2);
  assert.equal(await page.locator('#ruleGeoSelected .rule-geo-chip').count(),2);
  assert.equal(await page.locator('#ruleGeoTags').getAttribute('aria-busy'),'false');
  await page.locator('#applyRuleGeo').click();
  const values=await page.locator('#ruleGeoValues').inputValue();
  assert.ok(values.includes('geoip:test-ip'));
  assert.ok(values.includes('geosite:test-site'));
 }finally{await page.close();for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('GeoData status failure does not prevent dashboard loading and can be retried', async()=>{
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 let reads=0;
 try{
  await page.route('**/v1/geodata/status',r=>{
   reads++;
   if(reads!==2)return r.fulfill({status:503,json:{error:'database temporarily busy'}});
   return r.fulfill({json:{ready:true,extra_install_ready:true,assets:[{name:'geoip.dat',available:true,tags:1,size:1024}],extra_assets:[]}});
  });
  await page.goto(baseURL);
  await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.getByText('Статус недоступен',{exact:true}).waitFor();
  await page.locator('#geoStatusError').waitFor({state:'visible'});
  assert.match(await page.locator('#geoStatusError').innerText(),/database temporarily busy/);
  assert.equal(reads,1);
  await page.locator('#geoReload').click();
  await page.getByText('Активные файлы',{exact:true}).waitFor();
  await page.locator('#geoStatusError').waitFor({state:'hidden'});
  assert.equal(reads,2);
  await page.locator('#geoReload').click();
  await page.getByText('Статус недоступен',{exact:true}).waitFor();
  await page.locator('#geoStatusError').waitFor({state:'visible'});
  assert.equal(reads,3);
  await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="rules"]').click();
  await page.locator('.nav-item[data-page="rules"].active').waitFor();
 }finally{await page.close();}
});

test('slow GeoData status does not delay the dashboard or discard the open editor', async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 let releaseStatus;
 const delayedStatus=new Promise(resolve=>{releaseStatus=resolve;});
 let statusReads=0;
 try{
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[{id:'slow-status-test',name:'Slow status test',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'}]});
  await page.route('**/v1/geodata/status',async r=>{
   statusReads++;
   await delayedStatus;
   return r.fulfill({json:{ready:true,assets:[{name:'geoip.dat',available:true}],extra_assets:[]}});
  });
  await page.route('**/v1/geodata/browse?*',r=>r.fulfill({json:{categories:[{tag:'example',count:1}],total:1}}));
  await page.goto(baseURL);
  await page.getByText('API подключён',{exact:true}).waitFor();
  assert.equal(statusReads,1);
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.getByText('Проверка состояния…',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="rules"]').click();
  await page.locator('[data-edit-rule="0"]').click();
  await page.locator('#ruleComment').fill('Unsaved comment');
  await page.locator('#chooseRuleGeo').click();
  assert.equal(await page.locator('#chooseRuleGeo').isDisabled(),true);
  releaseStatus();
  await page.locator('#ruleGeoTags input[data-tag="geoip:example"]').waitFor();
  assert.equal(await page.locator('#ruleComment').inputValue(),'Unsaved comment');
  assert.equal(statusReads,1);
  await page.locator('#cancelRuleGeo').click();
 }finally{
  releaseStatus();
  await page.close();
  for(const k of Object.keys(routing))delete routing[k];
  Object.assign(routing,original);savedRouting=previousSave;
 }
});

test('GeoData local file upload shows actual transmission progress separately from server validation', async()=>{
 const page=await browser.newPage();page.setDefaultTimeout(5000);
 try{
  // Control browser upload events independently of server response timing.
  await page.addInitScript(()=>{
   class UploadFixture extends EventTarget{
    constructor(){super();this.upload=new EventTarget();this.headers={};}
    open(method,url){this.method=method;this.url=url;}
    setRequestHeader(name,value){this.headers[name]=value;}
    send(file){this.fileSize=file.size;window.__geoUploadFixture=this;}
   }
   window.XMLHttpRequest=UploadFixture;
  });
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,extra_install_ready:true,assets:[{name:'geoip.dat',available:true,tags:1,size:1024}],extra_assets:[]}}));
  await page.goto(baseURL);
  await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.getByText('Активные файлы',{exact:true}).waitFor();
  await page.locator('#geoAdd').click();
  await page.locator('#geoCustomTab').click();
  const form=page.locator('#geoListForm'),status=form.locator('[data-load-status]'),submit=form.locator('[type=submit]');
  await form.locator('[name=name]').fill('Local-Test');
  await form.locator('[name=geoip_file]').setInputFiles({name:'sample.dat',mimeType:'application/octet-stream',buffer:Buffer.alloc(100)});
  await submit.click();
  await page.waitForFunction(()=>!!window.__geoUploadFixture);
  const request=await page.evaluate(()=>{
   const x=window.__geoUploadFixture;
   return {method:x.method,kind:new URL(x.url,location.href).searchParams.get('kind'),size:x.fileSize,contentType:x.headers['Content-Type']};
  });
  assert.deepEqual(request,{method:'POST',kind:'geoip',size:100,contentType:'application/octet-stream'});
  await page.evaluate(()=>window.__geoUploadFixture.upload.dispatchEvent(new ProgressEvent('progress',{lengthComputable:true,loaded:25,total:100})));
  assert.match(await status.innerText(),/передача файла: 25%/);
  const progress=form.locator('.geo-load-progress');
  assert.equal(await progress.getAttribute('value'),'25');
  assert.equal(await progress.isVisible(),true);
  await page.evaluate(()=>window.__geoUploadFixture.upload.dispatchEvent(new ProgressEvent('load',{lengthComputable:true,loaded:100,total:100})));
  assert.match(await status.innerText(),/передано 100%, проверка на сервере/);
  assert.equal(await progress.getAttribute('value'),null);
  assert.match(await progress.getAttribute('aria-label'),/проверка на сервере/);
  assert.equal(await submit.isDisabled(),true);
  assert.doesNotMatch(await status.innerText(),/установлен/);
  await page.evaluate(()=>{
   const x=window.__geoUploadFixture;x.status=200;x.response={available:true};x.dispatchEvent(new Event('load'));
  });
  await status.getByText('Готово',{exact:false}).waitFor();
  assert.match(await status.innerText(),/GeoIP — установлен/);
  assert.equal(await progress.getAttribute('value'),'100');
  await page.waitForFunction(()=>!document.querySelector('#geoListForm [type=submit]').disabled);
  await page.evaluate(()=>{window.__geoUploadFixture=null;});
  await submit.click();
  await page.waitForFunction(()=>!!window.__geoUploadFixture);
  await page.evaluate(()=>{
   const x=window.__geoUploadFixture;x.status=422;x.response={error:'invalid test file'};x.dispatchEvent(new Event('load'));
  });
  await status.getByText('Ошибка: invalid test file',{exact:false}).waitFor();
  assert.doesNotMatch(await status.innerText(),/установлен/);
  assert.equal(await submit.isDisabled(),false);
  assert.equal(await progress.isVisible(),false);
 }finally{await page.close();}
});

test('GeoData version details expose exact verified hashes without implying a release version', async()=>{
 const page=await browser.newPage({viewport:{width:390,height:844}});page.setDefaultTimeout(5000);
 try{
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,extra_install_ready:true,assets:[{name:'geoip.dat',available:true,size:1024,tags:1,sha256:'a'.repeat(64),modified_at:'2026-11-29T10:00:00Z'}],extra_assets:[{name:'example.dat',source:'Example',kind:'geosite',available:true,sha256:'b'.repeat(64),modified_at:'2026-11-28T10:00:00Z'},{name:'bad.dat',source:'Invalid',kind:'geoip',available:false,sha256:'invalid'}]}}));
  await page.goto(baseURL);
  await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('#menuToggle').click();
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.getByText('Активные файлы',{exact:true}).waitFor();
  const details=page.locator('#geoSources .geo-version-details');
  assert.equal(await details.count(),3);
  assert.equal(await details.first().locator('code').isVisible(),false);
  for(let i=0;i<3;i++)await details.nth(i).locator('summary').click();
  assert.equal(await details.nth(0).locator('code').innerText(),'a'.repeat(64));
  assert.equal(await details.nth(1).locator('code').innerText(),'b'.repeat(64));
  assert.match(await details.nth(0).innerText(),/Изменён:/);
  assert.match(await details.nth(2).innerText(),/SHA-256: не указан/);
  assert.equal(await details.nth(2).locator('code').count(),0);
  assert.equal(await details.nth(0).locator('code').evaluate(el=>el.scrollWidth<=el.clientWidth+1),true);
 }finally{await page.close();}
});

test('GeoData saved sources distinguish matching hashes, other local versions and unavailable files', async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:900}});page.setDefaultTimeout(5000);
 let unavailable=false;
 try{
  const sources=['Match','Different','NoHash','Unavailable','Missing','UnknownHash'].map(name=>({name,geosite_url:'https://example.test/'+name+'.dat',geosite_sha256:name==='NoHash'?'':'a'.repeat(64)}));
  await page.route('**/v1/geodata/catalog',r=>r.fulfill({json:{sources}}));
  await page.route('**/v1/geodata/status',r=>unavailable?r.fulfill({status:503,json:{error:'fixture unavailable'}}):r.fulfill({json:{ready:true,extra_install_ready:true,assets:[{name:'geosite.dat',available:true,sha256:'c'.repeat(64)}],extra_assets:[
   {name:'match.dat',source:'Match',kind:'geosite',available:true,sha256:'A'.repeat(64)},
   {name:'older.dat',source:'Match',kind:'geosite',available:true,sha256:'b'.repeat(64)},
   {name:'different.dat',source:'Different',kind:'geosite',available:true,sha256:'b'.repeat(64)},
   {name:'nohash.dat',source:'NoHash',kind:'geosite',available:true,sha256:'b'.repeat(64)},
   {name:'bad.dat',source:'Unavailable',kind:'geosite',available:false,sha256:'a'.repeat(64)},
   {name:'unknown.dat',source:'UnknownHash',kind:'geosite',available:true}
  ]}}));
  await page.goto(baseURL);
  await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  const card=name=>page.locator('#geoSources .geo-source-card').filter({has:page.getByText(name,{exact:true})});
  for(const [name,status] of Object.entries({Match:'SHA-256 совпадает',Different:'другая SHA-256',NoHash:'SHA-256 источника не задана',Unavailable:'файл недоступен',Missing:'не загружен',UnknownHash:'SHA-256 файла неизвестна'})){
   await card(name).getByText('GeoSite — '+(status.includes('SHA-256')?'установлен · ':'')+status,{exact:true}).waitFor();
  }
  unavailable=true;
  await page.locator('#geoReload').click();
  await card('Match').getByText('GeoSite — статус недоступен',{exact:true}).waitFor();
  await card('Missing').getByText('GeoSite — статус недоступен',{exact:true}).waitFor();
 }finally{await page.close();}
});

test('ready GeoData preset starts one operation without exposing manual fields',async()=>{
 const page=await browser.newPage();page.setDefaultTimeout(7000);
 try{
  let starts=0,polls=0,allowFinish=false;
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,extra_install_ready:true,base_source:'Geo-Aggregator',assets:[{name:'geoip.dat',available:true,sha256:'a'.repeat(64)},{name:'geosite.dat',available:true,sha256:'b'.repeat(64)}],extra_assets:[]}}));
  await page.route('**/v1/geodata/preset-update*',r=>{
   if(r.request().method()==='POST'){
    starts++;assert.deepEqual(r.request().postDataJSON(),{name:'Geo-Aggregator',download_channel:{mode:'direct',profile_id:''}});
    return r.fulfill({status:202,json:{id:'test-1',phase:'download',done:false}});
   }
   polls++;
   return r.fulfill({json:allowFinish?{id:'test-1',phase:'finished',done:true,result:'activated'}:{id:'test-1',phase:'activate',done:false}});
  });
  await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.getByText('Активные файлы',{exact:true}).waitFor();
  await page.locator('#geoAdd').click();
  const button=page.locator('[data-preset-open="0"]'),status=page.locator('[data-preset-operation="0"] [data-load-status]');
  assert.equal(await button.innerText(),'Обновить');
  await button.click();
  await status.getByText('Проверка Xray и применение баз…',{exact:true}).waitFor();
  assert.equal(await button.isDisabled(),true);
  assert.equal(await page.locator('#geoPresetRows input').count(),0);
  assert.equal(await page.locator('#geoListForm').isVisible(),false);
  assert.equal(await page.locator('[data-preset-operation="0"] progress').getAttribute('value'),null);
  allowFinish=true;
  await status.getByText('Базы обновлены и применены',{exact:true}).waitFor();
  await page.waitForFunction(()=>!document.querySelector('[data-preset-open="0"]').disabled);
  assert.equal(starts,1);assert.ok(polls>=2);
  assert.equal(await page.locator('[data-preset-operation="0"] progress').getAttribute('value'),'100');
  await page.locator('#geoCustomTab').click();assert.equal(await page.locator('#geoListForm [name=geoip_sha256]').isVisible(),true);
 }finally{await page.close();}
});

test('ready GeoData preset reports server failure without showing successful progress',async()=>{
 const page=await browser.newPage();page.setDefaultTimeout(7000);
 try{
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,extra_install_ready:true,assets:[],extra_assets:[]}}));
  await page.route('**/v1/geodata/preset-update*',r=>r.fulfill({status:200,json:{id:'test-2',done:true,phase:'finished',error:'fixture rejected'}}));
  await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();
  await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');
  if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.getByText('Активные файлы',{exact:true}).waitFor();
  await page.locator('#geoAdd').click();
  const button=page.locator('[data-preset-open="0"]'),status=page.locator('[data-preset-operation="0"] [data-load-status]');
  await button.click();await status.getByText('Ошибка обновления: fixture rejected',{exact:true}).waitFor();
  await page.waitForFunction(()=>!document.querySelector('[data-preset-open="0"]').disabled);
  assert.equal(await page.locator('[data-preset-operation="0"] progress').isVisible(),false);
  assert.equal(await page.locator('#geoPresetRows input').count(),0);
 }finally{await page.close();}
});

test('GeoData groups installed provider files and shows separate verified tag counts',async()=>{
 for(const width of [1280,390]){
  const page=await browser.newPage({viewport:{width,height:900}});page.setDefaultTimeout(7000);
  try{
   const asset=(name,source,kind,tags,sha,available=true)=>({name,source,kind,tags,sha256:sha.repeat(64),size:4096,available});
   await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,base_source:'Geo-Aggregator',extra_install_ready:true,assets:[
    {name:'geoip.dat',available:true,tags:310,size:35981181,sha256:'a'.repeat(64)},
    {name:'geosite.dat',available:true,tags:1489,size:3005205,sha256:'b'.repeat(64)}
   ],extra_assets:[
    asset('ip.dat','RoscomVPN','geoip',12,'c'),asset('site.dat','RoscomVPN','geosite',34,'d'),
    asset('old.dat','RoscomVPN','geosite',31,'e'),asset('single.dat','ru_gov_zapret','geosite',1,'f'),
    asset('bad.dat','Broken','geosite',999,'1',false)
   ]}}));
   await page.route('**/v1/geodata/catalog',r=>r.fulfill({json:{sources:[{name:'RoscomVPN',geosite_url:'https://example.test/site.dat'}]}}));
   await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();
   if(width<600)await page.locator('#menuToggle').click();
   await page.locator('.nav-item[data-page="hydra"]').click();
   const summary=page.locator('[data-hydra-section="geo"] > summary');
   if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
   const cards=page.locator('#geoSources > .geo-source-card'),card=name=>cards.filter({has:page.getByText(name,{exact:true})});
   await card('RoscomVPN').getByText('34 тегов',{exact:false}).waitFor();
   assert.equal(await cards.count(),4);
   assert.equal(await card('RoscomVPN').count(),1);
   assert.equal(await card('RoscomVPN').locator('.geo-source-asset').count(),3);
   assert.match(await card('RoscomVPN').innerText(),/12 тегов/);
   assert.match(await card('RoscomVPN').innerText(),/31 тегов/);
   assert.match(await card('Geo-Aggregator').innerText(),/310 тегов/);
   assert.match(await card('Geo-Aggregator').innerText(),/1489 тегов/);
   assert.equal(await card('ru_gov_zapret').locator('.geo-source-asset').count(),1);
   assert.doesNotMatch(await card('Broken').innerText(),/999 тегов/);
   // GeoData status and saved catalog are independent requests. Wait for the saved source actions.
   await card('RoscomVPN').locator('[data-geo-edit]').waitFor();
   assert.equal(await card('RoscomVPN').locator('[data-geo-edit]').count(),1);
   assert.equal(await cards.evaluateAll(els=>els.every(el=>el.scrollWidth<=el.clientWidth+1)),true);
  }finally{await page.close();}
 }
});

test('GeoData picker orders installed files by provider then type with base pair first',async()=>{
 const page=await browser.newPage();page.setDefaultTimeout(7000);
 try{
  const a=(name,source,kind,available=true)=>({name,source,kind,available,sha256:'a'.repeat(64)});
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,base_source:'Geo-Aggregator',assets:[{name:'geosite.dat',available:true},{name:'geoip.dat',available:true}],extra_assets:[
   a('ros-ip.dat','RoscomVPN','geoip'),a('ru-ip.dat','RU-Block','geoip'),a('meta-site.dat','Meta-Rules','geosite'),a('ros-site.dat','RoscomVPN','geosite'),a('ru-site.dat','RU-Block','geosite'),a('zapret.dat','ru_gov_zapret','geosite'),a('hidden.dat','RU-Block','geosite',false),a('extra-base.dat','Geo-Aggregator','geoip'),a('custom.dat','Custom','geoip')
  ]}}));
  await page.route('**/v1/geodata/browse?*',r=>r.fulfill({json:{categories:[{tag:'same',count:1}],total:1}}));
  await page.goto(baseURL);await page.locator('[data-edit-rule="0"]').click();await page.locator('#chooseRuleGeo').click();
  const select=page.locator('#ruleGeoFile');
  assert.deepEqual(await select.locator('option').evaluateAll(els=>els.map(el=>el.value)),['geoip.dat','geosite.dat','extra-base.dat','ru-ip.dat','ru-site.dat','ros-ip.dat','ros-site.dat','zapret.dat','meta-site.dat','custom.dat']);
  await select.selectOption('ros-site.dat');
  await page.locator('#ruleGeoTags input[data-tag="ext:ros-site.dat:same"]').check();
  await select.selectOption('ru-ip.dat');
  await page.locator('#ruleGeoTags input[data-tag="ext-ip:ru-ip.dat:same"]').check();
  await page.locator('#applyRuleGeo').click();
  const values=await page.locator('#ruleGeoValues').inputValue();
  assert.ok(values.includes('ext:ros-site.dat:same'));assert.ok(values.includes('ext-ip:ru-ip.dat:same'));
 }finally{await page.close();}
});

test('GeoData selected categories show one readable row with original identity preserved',async()=>{
 const page=await browser.newPage({viewport:{width:390,height:844}});page.setDefaultTimeout(7000);
 const file='hr-geosite-RoscomVPN-'+'a'.repeat(64)+'.dat';
 const raw='ext:'+file+':epicgames';
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 try{
  Object.assign(routing,{enabled:true,domain_strategy:'',rules:[{id:'readable',name:'Readable',enabled:true,match_type:'domain',values:[raw,'geosite:google'],action:'direct'}]});
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,base_source:'Geo-Aggregator',assets:[{name:'geosite.dat',available:true}],extra_assets:[{name:file,source:'RoscomVPN',kind:'geosite',available:true,sha256:'a'.repeat(64)}]}}));
  await page.route('**/v1/geodata/browse?*',r=>r.fulfill({json:{categories:[{tag:'epicgames',count:1}],total:1}}));
  await page.goto(baseURL);await page.locator('[data-edit-rule="0"]').click();
  const rows=page.locator('#ruleGeoReadable .rule-geo-readable-row');
  assert.equal(await rows.count(),2);
  assert.match(await rows.first().innerText(),/epicgames/);
  assert.match(await rows.first().innerText(),/RoscomVPN · GeoSite/);
  assert.doesNotMatch(await rows.first().innerText(),/aaaaaa/);
  assert.equal(await page.locator('#ruleGeoValues').isVisible(),false);
  assert.equal(await rows.first().getAttribute('data-tag'),raw);
  const rects=await rows.evaluateAll(els=>els.map(e=>{const r=e.getBoundingClientRect();return {top:r.top,bottom:r.bottom};}));
  assert.ok(rects[1].top>=rects[0].bottom);
  await page.locator('#chooseRuleGeo').click();
  assert.equal(await page.locator('#ruleGeoSelected .rule-geo-readable-row').count(),2);
  await page.locator('#ruleGeoSelected .rule-geo-readable-row').first().locator('.rule-geo-readable-tag').click();
  await page.locator('#cancelRuleGeo').click();
  assert.equal(await rows.count(),2);
  await page.locator('#chooseRuleGeo').click();await page.locator('#applyRuleGeo').click();
  assert.equal(await page.locator('#ruleGeoValues').inputValue(),raw+'\ngeosite:google');
  await rows.nth(1).locator('.rule-geo-readable-tag').click();
  assert.equal(await page.locator('#ruleGeoValues').inputValue(),raw);
  await page.locator('#ruleEditorForm button[type=submit]').click();
  await page.locator('#toastClose').click();await page.locator('#saveRouting').click();
  await page.getByText('Настройки маршрутизации сохранены и применены').waitFor();
  assert.deepEqual(savedRouting.rules[0].values,[raw]);
 }finally{await page.close();for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('routing table shows readable GeoData destination and aligns all outgoing targets',async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const file='hr-geosite-RoscomVPN-'+'a'.repeat(64)+'.dat',raw='ext:'+file+':apple';
 try{
  Object.assign(routing,{enabled:true,default_action:'direct',default_profile_id:'',rules:[
   {id:'geo',name:'Geo',enabled:true,match_type:'domain',values:[raw,'geosite:google','domain:example.test'],action:'profile',profile_id:'foreign'},
   {id:'direct',name:'Direct',enabled:true,match_type:'domain',values:['domain:direct.test'],action:'direct'},
   {id:'blocked',name:'Block',enabled:true,match_type:'domain',values:['domain:block.test'],action:'block'}
  ]});
  for(const width of [1280,390]){
   const page=await browser.newPage({viewport:{width,height:844}});page.setDefaultTimeout(7000);
   try{
    await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,base_source:'Geo-Aggregator',assets:[{name:'geosite.dat',available:true}],extra_assets:[{name:file,source:'RoscomVPN',kind:'geosite',available:true}]}}));
    await page.goto(baseURL);
    const dest=page.locator('[data-rule="0"] .rules-destination');
    await dest.getByText('apple',{exact:true}).waitFor();
    assert.match(await dest.innerText(),/RoscomVPN · GeoSite/);
    assert.doesNotMatch(await dest.innerText(),/aaaaaa|ext:hr-/);
    assert.equal(await dest.locator('.rules-count').innerText(),'+2');
    const title=await dest.locator('.rules-destination-values').getAttribute('title');
    assert.match(title,/apple — RoscomVPN · GeoSite/);
    assert.doesNotMatch(title,/aaaaaa/);
    await page.locator('#routingDefaultTrigger').waitFor();
    const centers=await page.locator('.rules-outgoing .rule-route-badge,#routingDefaultTrigger').evaluateAll(els=>els.map(el=>{const r=el.getBoundingClientRect();return r.left+r.width/2;}));
    assert.equal(centers.length,4);
    assert.ok(Math.max(...centers)-Math.min(...centers)<=1.5,JSON.stringify(centers));
    assert.deepEqual(await page.locator('.rule-route-badge').allTextContents(),['foreign','DIRECT','BLOCKED']);
    await page.locator('[data-edit-rule="0"]').click();
    assert.match(await page.locator('#ruleGeoValues').inputValue(),new RegExp(raw));
   }finally{await page.close();}
  }
 }finally{for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('rule editor destination labels expose exact help text on hover and touch',async()=>{
 for(const mobile of [false,true]){
  const page=await browser.newPage({viewport:{width:mobile?390:1280,height:844},hasTouch:mobile,isMobile:mobile});page.setDefaultTimeout(7000);
  try{
   await page.goto(baseURL);await page.locator('#addRuleButton').click();
   const tips=[
    ['Домены и IP','Добавлять домены без http и https, поддомены подтягиваются автоматически'],
    ['GeoSite / GeoIP','Выберите категории из списка, предварительно загрузив нужные GeoDat файлы в разделе Hydra'],
    ['Связь доменов и IP','ИЛИ — любая группа: правило срабатывает, если совпадает домен или IP-адрес. Достаточно одного совпадения.\n\nИ — обе группы: правило срабатывает, только если одновременно совпадают домен и IP-адрес.\n\nГруппы формируются по типу условий, а не по полям ввода или источникам геобаз. GeoSite и обычные домены относятся к доменной группе, GeoIP и IP-адреса — к IP-группе. Внутри каждой группы достаточно одного совпадения.']
   ];
   for(const [label,expected] of tips){
    const trigger=page.getByRole('button',{name:'Пояснение: '+label,exact:true});
    assert.equal(await trigger.getAttribute('type'),'button');
    const geometry=await trigger.evaluate(el=>{
     const svg=el.querySelector('svg'),circle=svg.querySelector('circle'),mark=svg.querySelector('path'),dot=svg.querySelector('circle:last-child');
     const r=el.getBoundingClientRect(),s=svg.getBoundingClientRect();
     return {width:r.width,height:r.height,dx:(r.left+r.width/2)-(s.left+s.width/2),dy:(r.top+r.height/2)-(s.top+s.height/2),cx:circle.getAttribute('cx'),cy:circle.getAttribute('cy'),path:mark.getAttribute('d'),dot:dot.getAttribute('cx')};
    });
    assert.deepEqual(geometry,{width:15,height:15,dx:0,dy:0,cx:'8',cy:'8',path:'M8 4.5V8.5',dot:'8'});
    if(mobile)await trigger.tap();else await trigger.hover();
    const popup=page.locator('#smartHelpPopup');await popup.waitFor();
    assert.equal(await popup.innerText(),expected);
    assert.equal(await trigger.getAttribute('aria-describedby'),'smartHelpPopup');
    assert.ok(await popup.evaluate(el=>{const r=el.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.top>=0&&r.bottom<=innerHeight;}));
    await page.keyboard.press('Escape');assert.equal(await popup.isVisible(),false);
   }
   assert.equal(await page.locator('#ruleEditorForm').count(),1);
  }finally{await page.close();}
 }
});

test('DNS test tab filters catalog and probes selected profile without changing DNS settings',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(7000);const requests=[];
 try{
  await page.route('**/dns-catalog.json',r=>r.fulfill({json:{providers:[{name:'Fixture DNS',types:{DO53:'192.0.2.53:53',DOT:'tls://dns.example.test:853',DOH:'https://dns.example.test/dns-query'}}]}}));
  await page.route('**/v1/dns/probe',r=>{const q=r.request().postDataJSON();requests.push(q);return r.fulfill({json:{ok:true,latency_ms:42,transport:q.protocol==='DO53'?'TCP':q.protocol==='DOT'?'TLS':'HTTPS',rcode:'NXDOMAIN'}});});
  await page.goto(baseURL);await page.locator('.nav-item[data-page="dns"]').click();
  await page.locator('[data-dns-tab="dnstest"]').click();
  assert.equal(await page.locator('[data-dns-tab="smartdns"]').count(),0);
  await page.locator('#dnsProbeSearch').fill('Fixture DNS');await page.getByText('Fixture DNS',{exact:true}).waitFor();
  await page.locator('#dnsProbeRoute').selectOption('foreign');await page.locator('#dnsProbeStart').click();
  await page.getByText('Выполнено 3 из 3 запросов').waitFor();
  assert.equal(requests.length,3);assert.ok(requests.every(r=>r.profile_id==='foreign'));
  assert.equal(await page.locator('#dnsProbeRows .dns-probe-ok').count(),3);
  for(const theme of ['dark','light']){
   await page.evaluate(theme=>document.documentElement.dataset.theme=theme,theme);
   const colors=[];
   for(const protocol of ['DO53','DOT','DOH']){
    const header=await page.locator('[data-dns-probe-sort="'+protocol+'"]').evaluate(el=>getComputedStyle(el).color);
    const cell=await page.locator('.dns-probe-ok[data-protocol="'+protocol+'"]').evaluate(el=>getComputedStyle(el).color);
    assert.equal(header,cell);colors.push(cell);
   }
   assert.equal(new Set(colors).size,3);
  }
  await page.locator('[data-dns-tab="servers"]').click();await page.locator('#dnsAddServer').click();
  for(const protocol of ['DO53','DOT','DOH']){
   const button=page.locator('.dns-modal-protocol [data-protocol="'+protocol+'"]');
   await button.click();
   const match=await button.evaluate((el,protocol)=>{const sample=document.createElement('span');sample.style.color='var(--dns-'+protocol.toLowerCase()+')';el.append(sample);const equal=getComputedStyle(el).color===getComputedStyle(sample).color;sample.remove();return equal;},protocol);
   assert.ok(match,protocol);
  }
  await page.locator('.dns-add-modal [data-close]').click();await page.locator('[data-dns-tab="dnstest"]').click();

  await page.locator('#dnsProbeAdd').click();const form=page.getByRole('form',{name:'Свой DNS для теста'});
  await form.locator('[name="name"]').fill('Fixture Custom');await form.locator('[name="DO53"]').fill('192.0.2.54:53');await form.locator('button[type=submit]').click();
  await page.locator('#dnsProbeSearch').fill('Fixture Custom');await page.getByText('Fixture Custom',{exact:true}).waitFor();
 }finally{await page.close();}
});

test('DNS test toolbar uses panel theme, aligned controls and hardware-neutral route help',async()=>{
 for(const width of [1280,390]){
  const page=await browser.newPage({viewport:{width,height:844}});page.setDefaultTimeout(7000);
  try{
   await page.route('**/dns-catalog.json',r=>r.fulfill({json:{providers:[]}}));
   await page.goto(baseURL);
   if(width<600)await page.locator('#menuToggle').click();
   await page.locator('.nav-item[data-page="dns"]').click();
   await page.locator('[data-dns-tab="dnstest"]').click();
   for(const theme of ['dark','light']){
    await page.evaluate(theme=>document.documentElement.dataset.theme=theme,theme);
    const sizes=await page.locator('#dnsProbeSearch,#dnsProbeAdd,#dnsProbeRoute,#dnsProbeStart').evaluateAll(els=>els.map(el=>{const r=el.getBoundingClientRect();return {h:r.height,y:r.top,right:r.right,left:r.left};}));
    assert.ok(sizes.every(x=>x.h===38),JSON.stringify(sizes));
    assert.equal(sizes[0].y,sizes[1].y);assert.equal(sizes[2].y,sizes[3].y);
    if(width>760)assert.equal(sizes[0].y,sizes[2].y);
    for(const id of ['dnsProbeSearch','dnsProbeRoute']){
     const themed=await page.locator('#'+id).evaluate(el=>{const sample=document.createElement('span');sample.style.backgroundColor='var(--surface2)';el.parentElement.append(sample);const equal=getComputedStyle(sample).backgroundColor===getComputedStyle(el).backgroundColor;sample.remove();return equal;});
     assert.ok(themed,id);
    }
   }
   const route=page.locator('#dnsProbeRoute'),label=page.locator('#dnsProbeRouteLabel');
   assert.equal(await label.innerText(),'Авто — системная маршрутизация');
   assert.ok(await page.locator('#dnsProbeStart').evaluate(el=>el.getBoundingClientRect().width>=100));
   if(width>760)assert.ok(await page.locator('#dnsProbeStart').evaluate(el=>el.getBoundingClientRect().width>=132));
   for(const value of ['foreign','']){
    await route.selectOption(value);
    assert.equal(await label.innerText(),value||'Авто — системная маршрутизация');
    const gap=await page.locator('.dns-probe-route').evaluate(el=>{const a=el.querySelector('.dns-probe-route-label').getBoundingClientRect(),b=el.querySelector('.smart-help-trigger').getBoundingClientRect(),r=el.getBoundingClientRect();return {gap:b.left-a.right,inside:b.right<r.right};});
    assert.ok(gap.gap>=0&&gap.gap<=7&&gap.inside,JSON.stringify(gap));
   }
   await page.locator('.dns-probe-route .smart-help-trigger').hover();
   const popup=page.locator('#smartHelpPopup');await popup.waitFor();
   assert.match(await popup.innerText(),/устройства, на котором установлен HydraRoute Core/);
   assert.doesNotMatch(await popup.innerText(),/nanopi/i);
  }finally{await page.close();}
 }
});

test('DNS test errors stay compact and reveal complete diagnostics on hover',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844},hasTouch:true});page.setDefaultTimeout(7000);
 const details={DO53:'read udp 192.0.2.1:45555->192.0.2.53:53: i/o timeout',DOT:'dial tcp: lookup dns.example.test on 192.0.2.1:53: no such host',DOH:'HTTP 505'};
 try{
  await page.route('**/dns-catalog.json',r=>r.fulfill({json:{providers:[{name:'Fixture Error DNS',types:{DO53:'192.0.2.53:53',DOT:'tls://dns.example.test:853',DOH:'https://dns.example.test/dns-query'}}]}}));
  await page.route('**/v1/dns/probe',r=>{const p=r.request().postDataJSON().protocol;return r.fulfill({json:{ok:false,error:details[p],transport:p==='DO53'?'UDP':p==='DOT'?'TLS':'HTTPS'}});});
  await page.goto(baseURL);await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="dnstest"]').click();
  await page.locator('#dnsProbeSearch').fill('Fixture Error DNS');await page.getByText('Fixture Error DNS',{exact:true}).waitFor();
  await page.locator('#dnsProbeStart').click();await page.getByText('Выполнено 3 из 3 запросов').waitFor();
  assert.deepEqual(await page.locator('#dnsProbeRows .dns-probe-error').allTextContents(),['Нет ответа','Имя не разрешено','HTTP 505']);
  for(const p of Object.keys(details)){
   const el=page.locator('.dns-probe-error[data-protocol="'+p+'"]');await el.hover();
   const popup=page.locator('#smartHelpPopup');
   const help=await popup.innerText();
   const expected={DO53:'Истекло время ожидания DNS-проверки',DOT:'Не удалось определить IP-адрес DNS-сервера',DOH:'не поддерживает использованную версию HTTP'};
   assert.ok(help.includes(expected[p]),help);
   assert.ok(help.includes('Техническая информация:'),help);
   assert.ok(help.includes(details[p]),help);
   assert.equal(await el.locator('svg,.smart-help-trigger').count(),0);
   await el.click();
   assert.ok(await popup.isVisible());
   await page.keyboard.press('Escape');
  }
  const widths=await page.locator('.dns-probe-table-wrap').evaluate(el=>({scroll:el.scrollWidth,client:el.clientWidth}));
  assert.ok(widths.scroll<=widths.client+1,JSON.stringify(widths));
  await page.setViewportSize({width:390,height:844});
  const error=page.locator('.dns-probe-error[data-protocol="DO53"]');
  await error.scrollIntoViewIfNeeded();await error.tap();
  const mobilePopup=page.locator('#smartHelpPopup');
  assert.ok(await mobilePopup.isVisible());
  assert.match(await mobilePopup.innerText(),/Истекло время ожидания DNS-проверки/);
  assert.ok(await mobilePopup.evaluate(el=>{const r=el.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.top>=0&&r.bottom<=innerHeight;}));

 }finally{await page.close();}
});

test('DNS statistics toggles, settings, filtering and clear work without DNS restart',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(7000);
 const data={enabled:false,log_enabled:false,limit:1000,since:'2026-11-29T17:00:00Z',stats:{total:2,success:1,blocked:1,errors:0,avg_latency_ms:5},queries:[{time:'2026-11-29T17:00:01Z',domain:'local.test',type:'A',result:'success',rcode:'NOERROR',latency_ms:1},{time:'2026-11-29T17:00:02Z',domain:'blocked.test',type:'A',result:'blocked',rcode:'NOERROR',latency_ms:9}],top_domains:[],top_blocked:[]};
 try{
  await page.route('**/v1/dns/statistics',async r=>{const method=r.request().method();if(method==='PUT')Object.assign(data,r.request().postDataJSON());if(method==='POST'){data.stats={total:0};data.queries=[];}await r.fulfill({json:data});});
  await page.goto(baseURL);await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="stats"]').click();
  const toggle=page.locator('#dnsStatToggle');await toggle.waitFor();
  assert.equal(await page.locator('#dnsStatContent').innerText(),'');
  await toggle.click();await page.getByText('● Включено',{exact:true}).waitFor();
  assert.equal(data.log_enabled,true);
  await page.getByText('Журнал DNS-запросов',{exact:true}).waitFor();

  await page.locator('#dnsStatSettings').click();const form=page.locator('.dns-add-modal');
  const sw=form.getByRole('switch',{name:'Журнал DNS-запросов'});
  assert.ok(await sw.isChecked());
  for(const width of [1280,390]){
   await page.setViewportSize({width,height:844});
   const geometry=await sw.evaluate(el=>{const r=el.getBoundingClientRect(),t=el.parentElement.getBoundingClientRect(),label=el.closest('label').getBoundingClientRect();return {width:r.width,height:r.height,track:t.width,label:label.width};});
   assert.equal(geometry.width,32);assert.equal(geometry.height,18);assert.equal(geometry.track,32);assert.ok(geometry.label>geometry.width);
  }
  await page.setViewportSize({width:1280,height:844});
  await sw.uncheck();await form.locator('[name="limit"]').fill('250');await form.getByRole('button',{name:'Сохранить'}).click();
  await page.getByText('● Только счётчики',{exact:true}).waitFor();
  assert.equal(data.log_enabled,false);assert.equal(data.limit,250);
  await page.locator('#dnsStatEnableLog').click();
  await page.getByText('● Включено',{exact:true}).waitFor();
  await page.getByText('Журнал DNS-запросов',{exact:true}).waitFor();
  assert.equal(data.log_enabled,true);
  await page.locator('#dnsStatSearch').fill('blocked');assert.equal(await page.locator('#dnsStatContent tbody tr').count(),1);
  assert.match(await page.locator('#dnsStatContent tbody').innerText(),/blocked.test/);
  page.once('dialog',d=>d.accept());await page.locator('#dnsStatClear').click();await page.getByText('0 записей · 1 / 1').waitFor();
  await toggle.click();await page.getByText('● Выключено',{exact:true}).waitFor();
  assert.equal(await page.locator('#dnsStatContent').innerText(),'');
 }finally{await page.close();}
});

test('DNS blocking original layout controls, dialogs and domain policy check',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(7000);
 const snap={sources:[],blocked_count:0,allowed_count:0,custom_block:[],custom_allow:[],settings:{autoUpdate:false,updateTime:'04:30',iface:''},next_update:null};
 let enabled=false;const updates=[];const source={id:'1',name:'HaGeZi Pro',url:'https://example.test/pro.txt',enabled:true,count:230523};
 try{
  await page.route('**/v1/dns',async r=>{if(r.request().method()!=='GET')return r.continue();await r.fulfill({json:{config:{enabled:true,blocking_enabled:enabled,listen:'127.0.0.1',port:5353,servers:[],hosts:[],rules:[],blocklists:[]},status:{running:true},stats:{}}});});
  await page.route('**/v1/dns/blocklists?summary=1',r=>r.fulfill({json:snap}));
  await page.route('**/v1/dns/blocklists/control',r=>{enabled=r.request().postDataJSON().enabled;if(enabled&&!snap.sources.length){snap.sources=[source];snap.blocked_count=source.count;snap.settings.autoUpdate=true;}return r.fulfill({json:{enabled,created_source:enabled?'1':''}});});
  await page.route('**/v1/dns/blocklists/1/refresh',r=>r.fulfill({json:{source}}));
  await page.route('**/v1/dns/blocklists/1',r=>{updates.push(r.request().postDataJSON());Object.assign(source,r.request().postDataJSON());return r.fulfill({json:{source}});});
  await page.route('**/v1/dns/blocklists/custom',r=>{const f=r.request().postDataJSON();snap.custom_block=[f.block];snap.custom_allow=[f.allow];return r.fulfill({json:snap});});
  await page.route('**/v1/dns/blocklists/settings',r=>{snap.settings=r.request().postDataJSON();return r.fulfill({json:{settings:snap.settings}});});
  await page.route('**/v1/dns/blocklists/check',r=>r.fulfill({json:{domain:r.request().postDataJSON().domain,enabled,blocked:true,matched:true,source:'blocklist'}}));
  await page.goto(baseURL);await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="blocking"]').click();
  await page.locator('#dnsBlockEnabled').check();await page.getByText('HaGeZi Pro',{exact:true}).waitFor();
  await page.locator('#dnsCheckDomain').fill('ads.example.test');await page.locator('#dnsCheck').click();await page.getByText('Заблокирован',{exact:true}).waitFor();
  await page.locator('#dnsCheckClear').click();assert.equal(await page.locator('#dnsCheckDomain').inputValue(),'');
  await page.getByRole('button',{name:'Изменить список'}).click();let form=page.getByRole('form',{name:'Изменить список'});await form.locator('[name=name]').fill('HaGeZi Pro updated');await form.getByRole('button',{name:'Сохранить'}).click();await page.getByText('HaGeZi Pro updated',{exact:true}).waitFor();assert.equal(updates[0].name,'HaGeZi Pro updated');
  await page.locator('#dnsBlockCustomEdit').click();form=page.getByRole('form',{name:'Свои правила'});await form.locator('[name=block]').fill('ads.example.test');await form.locator('[name=allow]').fill('safe.example.test');await form.getByRole('button',{name:'Сохранить'}).click();await page.getByText(/1 записей · ads.example.test/).waitFor();
  await page.locator('#dnsBlockSettings').click();form=page.getByRole('form',{name:'Обновление списков'});await form.locator('[name=time]').fill('05:15');await form.getByRole('button',{name:'Сохранить'}).click();await form.waitFor({state:'detached'});assert.equal(snap.settings.updateTime,'05:15');
  await page.locator('#dnsBlockEnabled').uncheck();await page.getByText('● Выключено',{exact:true}).waitFor();await page.getByText('HaGeZi Pro updated',{exact:true}).waitFor();
 }finally{await page.close();}
});

test('Smart Health Monitor hides legacy SmartDNS component but keeps DNS',async()=>{
 const page=await browser.newPage();
 try{
  await page.route('**/v1/health/smart',r=>r.fulfill({json:{local:{checks:[{name:'dns',state:'healthy'},{name:'smartdns',state:'disabled'},{name:'geodata',state:'healthy'}]}}}));
  await page.goto(baseURL);
  await page.locator('.nav-item[data-page="network"]').click();
  await page.locator('[data-network-tab="smart-health"]').click();
  const cards=page.locator('.smart-health-component');
  await cards.filter({hasText:'GeoData'}).waitFor();
  assert.equal(await cards.count(),2);
  assert.equal(await cards.filter({hasText:'SmartDNS'}).count(),0);
  assert.equal(await cards.filter({hasText:'DNS'}).count(),1);
 }finally{await page.close();}
});

test('rule editor close remains clickable after scrolling and domain prefixes round trip',async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const values=['domain:saby.ru','full:example.test','keyword:sample','regexp:^example[.]test$','192.0.2.0/24','domain:123.45'];
 try{
  Object.assign(routing,{enabled:true,default_action:'direct',default_profile_id:'',rules:[{id:'direct',name:'Direct',enabled:true,match_type:'mixed',values,action:'direct'}]});
  for(const width of [1280,390]){
   const page=await browser.newPage({viewport:{width,height:600},hasTouch:width===390});page.setDefaultTimeout(7000);
   try{
    await page.goto(baseURL);
    const dest=page.locator('[data-rule="0"] .rules-destination-values');
    await dest.getByText('saby.ru',{exact:true}).waitFor();
    assert.doesNotMatch(await dest.getAttribute('title'),/domain:saby[.]ru/);
    await page.locator('[data-edit-rule="0"]').click();
    const field=page.locator('#ruleHostValues');
    assert.equal(await field.inputValue(),['saby.ru',...values.slice(1)].join('\n'));
    await field.fill('unsaved.test');
    await page.locator('.rules-modal').evaluate(el=>el.scrollTop=el.scrollHeight);
    const close=page.locator('#cancelRuleEditor');
    if(width===390)await close.tap();else await close.click();
    await page.locator('#ruleEditorForm').waitFor({state:'detached'});
    await page.locator('[data-edit-rule="0"]').click();
    assert.equal(await field.inputValue(),['saby.ru',...values.slice(1)].join('\n'));
    await page.keyboard.press('Escape');
    await page.locator('#ruleEditorForm').waitFor({state:'detached'});
    await page.locator('[data-edit-rule="0"]').click();
    await page.locator('#ruleEditorForm button[type=submit]').click();
    await page.locator('#ruleEditorForm').waitFor({state:'detached'});
    await page.locator('#saveRouting').click();
    await page.waitForFunction(()=>document.querySelector('.toast.show')?.textContent.includes('сохран'));
    assert.deepEqual(savedRouting.rules[0].values,values);
   }finally{await page.close();}
  }
 }finally{for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('selected GeoSite list uses themed scrolling and default target uses medium-bold text',async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 try{
  Object.assign(routing,{enabled:true,default_action:'profile',default_profile_id:'foreign',rules:[{id:'geo-scroll',name:'Direct',enabled:true,match_type:'domain',action:'direct',values:Array.from({length:14},(_,i)=>'geosite:fixture-'+i)}]});
  for(const theme of ['dark','light']){
   const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(7000);
   try{
    await page.addInitScript(t=>localStorage.setItem('hr-theme',t),theme);
    await page.goto(baseURL);
    const target=page.locator('#routingDefaultTrigger');await target.waitFor();
    assert.equal(await target.evaluate(e=>getComputedStyle(e).fontWeight),'600');
    assert.equal(await target.evaluate(e=>getComputedStyle(e).borderRadius),'999px');
    assert.equal(await target.evaluate(e=>getComputedStyle(e).paddingLeft),'20px');
    assert.equal(await target.evaluate(e=>getComputedStyle(e).paddingRight),'28px');
    await target.click();
    assert.equal(await page.locator('.rules-default-option').first().evaluate(e=>getComputedStyle(e).fontWeight),'600');
    await page.keyboard.press('Escape');
    await page.locator('[data-edit-rule="0"]').click();
    const list=page.locator('#ruleGeoReadable');
    const s=await list.evaluate(el=>{const style=getComputedStyle(el);el.scrollTop=100;return {width:style.scrollbarWidth,color:style.scrollbarColor,legacyWidth:getComputedStyle(el,'::-webkit-scrollbar').width,button:getComputedStyle(el,'::-webkit-scrollbar-button').display,scroll:el.scrollTop};});
    assert.equal(s.width,'thin');assert.notEqual(s.color,'auto');assert.equal(s.legacyWidth,'9px');assert.equal(s.button,'none');assert.ok(s.scroll>0);
   }finally{await page.close();}
  }
 }finally{for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('panel updater checks first, installs only available version and resumes polling',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
 let stage='idle',calls=[],reads=0;
 try{
  await page.route('**/v1/panel/update',async r=>{
   const method=r.request().method();
   if(method==='POST'){const body=r.request().postDataJSON();calls.push(body);stage=body.action==='check'?'checking':'downloading';reads=0;}
   else if(stage==='checking'&&++reads>=1)stage='available';
   else if(stage==='downloading'&&++reads>=1)stage='restarting';
   else if(stage==='restarting'&&++reads>=3)stage='done';
   if(method==='GET'&&stage==='restarting'&&reads===2)return r.fulfill({status:503,json:{error:'service restarting'}});
   await r.fulfill({json:{installed:stage==='done'?'v0.2.0':'v0.1.0',architecture:'arm64',phase:stage,available:['available','downloading','restarting','done'].includes(stage)?'v0.2.0':'',notes:'Test release notes',ready:stage==='available',message:stage==='done'?'Обновление установлено':''}});
  });
  await page.goto(baseURL);
  await page.locator('#panelUpdateButton').click();
  const modal=page.locator('#panelUpdateOverlay'),action=page.locator('#panelUpdateAction');
  await modal.getByText('v0.1.0',{exact:true}).waitFor();
  assert.equal(await action.innerText(),'Проверить обновления');
  assert.equal(await modal.getByRole('button',{name:'Обновить HydraRoute Core',exact:true}).count(),0);
  await action.click();
  await modal.getByRole('button',{name:'Обновить HydraRoute Core',exact:true}).waitFor();
  assert.equal(calls.length,1);assert.deepEqual(calls[0],{action:'check'});
  assert.match(await modal.innerText(),/Test release notes/);
  await action.click();
  await modal.getByRole('progressbar').waitFor();
  await modal.getByText('Обновление успешно завершено',{exact:true}).waitFor();
  assert.equal(await action.innerText(),'Проверить обновления');
  assert.deepEqual(calls[1],{action:'install',tag:'v0.2.0'});
  await modal.getByText('v0.2.0',{exact:true}).waitFor();
  await page.keyboard.press('Escape');await modal.waitFor({state:'detached'});
 }finally{await page.close();}
});

test('panel updater resumes verified result after required reauthentication',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(10000);
 let stage='available',loggedIn=true,installs=0;
 try{
  await page.route('**/v1/panel/update',async r=>{
   if(!loggedIn)return r.fulfill({status:401,json:{error:'Войдите в панель'}});
   if(r.request().method()==='POST'){
    assert.deepEqual(r.request().postDataJSON(),{action:'install',tag:'v1.0.1'});
    installs++;stage='restarting';
    await r.fulfill({json:{installed:'v1.0.0',architecture:'arm64',phase:stage,available:'v1.0.1',ready:false}});
    loggedIn=false;return;
   }
   return r.fulfill({json:{installed:stage==='done'?'v1.0.1':'v1.0.0',architecture:'arm64',phase:stage,available:'v1.0.1',ready:stage==='available',notes:'Test changes'}});
  });
  await page.route('**/v1/system/metrics',r=>loggedIn?r.continue():r.fulfill({status:401,json:{error:'Войдите в панель'}}));
  await page.route('**/auth/login',async r=>{assert.equal(r.request().method(),'POST');loggedIn=true;stage='done';await r.fulfill({json:{ok:true}});});
  await page.goto(baseURL);await page.locator('#panelUpdateButton').click();
  const modal=page.locator('#panelUpdateOverlay');
  await modal.getByRole('button',{name:'Обновить HydraRoute Core',exact:true}).click();
  const reauth=modal.getByRole('button',{name:'Войти и проверить результат'});
  await reauth.waitFor();
  await page.waitForTimeout(3300);
  assert.equal(new URL(page.url()).pathname,'/');
  assert.equal(await modal.getByText('Обновление успешно завершено',{exact:true}).count(),0);
  assert.equal(installs,1);
  await reauth.click();
  await page.waitForURL('**/login');
  await page.getByText('Войдите снова, чтобы проверить результат обновления HydraRoute Core.',{exact:true}).waitFor();
  await page.locator('#username').fill('test-admin');await page.locator('#password').fill('test-password-only');
  await page.locator('#submit').click();
  await modal.getByText('Обновление успешно завершено',{exact:true}).waitFor();
  await modal.getByText('v1.0.1',{exact:true}).waitFor();
  assert.equal(await page.evaluate(()=>sessionStorage.getItem('hrcore-pending-panel-install')),null);
  assert.equal(installs,1);
  await page.waitForTimeout(1700);
  assert.equal(await modal.getByText('Обновление успешно завершено',{exact:true}).count(),1);
  await page.keyboard.press('Escape');await modal.waitFor({state:'detached'});
  loggedIn=false;
  await page.waitForURL('**/login');
 }finally{await page.close();}
});

test('new dashboard reports a completed legacy update once after login',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
 try{
  await page.route('**/v1/panel/update',r=>r.fulfill({json:{installed:'v1.0.1',available:'v1.0.1',architecture:'arm64',phase:'done',ready:false}}));
  await page.goto(baseURL);
  const modal=page.locator('#panelUpdateOverlay');
  await modal.getByText('Обновление успешно завершено',{exact:true}).waitFor();
  await modal.getByText('v1.0.1',{exact:true}).waitFor();
  assert.equal(await page.evaluate(()=>localStorage.getItem('hrcore-last-notified-update')),'v1.0.1');
  await page.reload();await page.waitForTimeout(2000);
  assert.equal(await modal.count(),0);
 }finally{await page.close();}
});

test('panel updater refuses a mismatched completion result',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
 try{
  await page.addInitScript(()=>sessionStorage.setItem('hrcore-pending-panel-install',JSON.stringify({tag:'v1.0.1',until:Date.now()+60000})));
  await page.route('**/v1/panel/update',r=>r.fulfill({json:{installed:'v1.0.0',architecture:'arm64',phase:'done',ready:false}}));
  await page.goto(baseURL);const modal=page.locator('#panelUpdateOverlay');
  await modal.getByText('Результат установки не подтверждён агентом. Проверьте установленную версию.',{exact:true}).waitFor();
  await page.waitForTimeout(1700);
  assert.equal(await modal.getByText('Обновление успешно завершено',{exact:true}).count(),0);
 }finally{await page.close();}
});

test('panel updater preserves themed notes scrolling across status polls',async()=>{
 for(const theme of ['dark','light']){
  const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
  let reads=0,message='Доступно обновление';
  try{
   await page.addInitScript(t=>localStorage.setItem('hr-theme',t),theme);
   await page.route('**/v1/panel/update',r=>{reads++;return r.fulfill({json:{installed:'v1.0.0',architecture:'arm64',phase:'available',available:'v1.0.1',ready:true,message,notes:Array.from({length:80},(_,i)=>'Change '+i+' — release note').join('\n')}});});
   await page.goto(baseURL);await page.locator('#panelUpdateButton').click();
   const notes=page.locator('.panel-update-notes'),details=page.locator('#panelUpdateContent details');
   await notes.waitFor();
   assert.equal(await notes.evaluate(el=>getComputedStyle(el).scrollbarWidth),'thin');
   assert.notEqual(await notes.evaluate(el=>getComputedStyle(el).scrollbarColor),'auto');
   await notes.hover();await page.mouse.wheel(0,480);
   await page.waitForFunction(()=>document.querySelector('.panel-update-notes').scrollTop>0);
   await notes.evaluate(el=>{el.dataset.testIdentity='original';});
   const top=await notes.evaluate(el=>el.scrollTop),before=reads;
   await page.waitForTimeout(3300);
   assert.ok(reads>=before+2);
   assert.equal(await notes.getAttribute('data-test-identity'),'original');
   assert.equal(await notes.evaluate(el=>el.scrollTop),top);
   message='Обновление готово';
   await page.getByText(message,{exact:true}).waitFor();
   assert.equal(await notes.evaluate(el=>el.scrollTop),top);
   await details.locator('summary').click();await page.waitForTimeout(1700);
   assert.equal(await details.evaluate(el=>el.open),false);
   await details.locator('summary').click();
   await notes.focus();await page.keyboard.press('End');
   await page.waitForFunction(()=>{const el=document.querySelector('.panel-update-notes');return el.scrollTop>=el.scrollHeight-el.clientHeight-2;});
  }finally{await page.close();}
 }
});

test('Docker dashboard describes image updates without system updater actions',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
 let mutations=0;
 try{
  await page.route('**/v1/panel/update',r=>{
   if(r.request().method()!=='GET')mutations++;
   return r.fulfill({json:{installed:'v1.0.1',architecture:'arm64',phase:'container',ready:false,message:'Docker: обновите образ через Docker Compose.'}});
  });
  await page.goto(baseURL);await page.locator('#panelUpdateButton').click();
  const action=page.locator('#panelUpdateAction');
  await page.getByText('Docker: обновите образ через Docker Compose.',{exact:true}).waitFor();
  assert.equal(await action.innerText(),'Обновление через Docker');
  assert.equal(await action.isDisabled(),true);
  assert.equal(mutations,0);
 }finally{await page.close();}
});

test('panel updater current version never offers install',async()=>{
 const page=await browser.newPage({viewport:{width:390,height:844}});page.setDefaultTimeout(7000);let checked=false;
 try{
  await page.route('**/v1/panel/update',r=>{if(r.request().method()==='POST')checked=true;return r.fulfill({json:{installed:'v0.1.0',architecture:'amd64',phase:checked?'current':'idle',ready:false,message:checked?'Установлена последняя версия':''}});});
  await page.goto(baseURL);await page.locator('#panelUpdateButton').click();
  await page.locator('#panelUpdateContent').getByText('v0.1.0',{exact:true}).waitFor();
  await page.locator('#panelUpdateAction').click();
  await page.getByText('Установлена последняя версия',{exact:true}).waitFor();
  assert.equal(await page.locator('#panelUpdateAction').innerText(),'Проверить обновления');
 }finally{await page.close();}
});

test('DNS general state, unclipped help and single source of shared DNS settings',async()=>{
 for(const width of [1280,390]){
  const page=await browser.newPage({viewport:{width,height:844}});page.setDefaultTimeout(7000);
  let running=false;
  try{
   await page.route('**/v1/dns',r=>r.fulfill({json:{config:{enabled:running,servers:[{name:'Fixture DNS',protocol:'DoH',address:'https://example.test/dns-query',enabled:true}],hosts:[]},status:{running,routing_geo_categories:25,routing_geo_missing:0,routing_geo_limited:0,routing_geo_excluded:2},stats:{}}}));
   await page.goto(baseURL);if(!await page.locator('.nav-item[data-page="dns"]').isVisible())await page.locator('#menuToggle').click();await page.locator('.nav-item[data-page="dns"]').click();
   await page.locator('.dns-core-runtime-note').waitFor();
   assert.match(await page.locator('.dns-core-runtime-note').innerText(),/выключена.*не применяются/);
   assert.equal(await page.locator('#dnsCoreServers').count(),0);
   await page.locator('[data-dns-tab="service"]').click();
   await page.locator('.dns-service-section>summary').filter({hasText:/^Общий DNS/}).click();
   const gap=await page.locator('#dnsAddServer').evaluate(el=>el.getBoundingClientRect().top-document.querySelector('#dnsCoreServers').getBoundingClientRect().bottom);
   assert.ok(gap>=13&&gap<=16,'add server gap: '+gap);
   assert.ok((await page.locator('#dnsAddServer').boundingBox()).height>=42);
   const help=page.locator('[aria-label="Пояснение: DNS-серверы"]');
   await help.scrollIntoViewIfNeeded();await help.hover();
   const popup=page.locator('#smartHelpPopup');await popup.waitFor();
   const bounds=await popup.evaluate(el=>{const r=el.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,parent:el.parentElement.tagName};});
   assert.equal(bounds.parent,'BODY');assert.ok(bounds.left>=0&&bounds.right<=width+1&&bounds.top>=0&&bounds.bottom<=845,JSON.stringify(bounds));
   await page.keyboard.press('Escape');
   await page.locator('[data-dns-tab="service"]').click();
   assert.equal(await page.locator('.dns-service-section>summary').filter({hasText:/^Общий DNS/}).count(),1);
   await page.locator('.dns-service-section>summary').filter({hasText:'DNS для правил'}).click();
   assert.match(await page.locator('.dns-service-section').filter({hasText:'DNS для правил'}).innerText(),/категорий в индексе — 25, недоступно — 0, за пределами лимита — 0, неподдерживаемых записей — 2/);
   assert.ok(await page.locator('[data-dns-rule-id]').count()>0);
   assert.equal(await page.locator('[data-dns-rule-id]:not(:checked)').count(),0);
   const ruleHelp=page.locator('[aria-label="Пояснение: DNS для правил"]');
   await ruleHelp.scrollIntoViewIfNeeded();await ruleHelp.hover();
   await popup.waitFor();
   assert.match(await popup.innerText(),/последовательно.*NXDOMAIN/s);
   assert.match(await popup.innerText(),/включая новые/);
   assert.match(await popup.innerText(),/исключены все/);
   const ruleBounds=await popup.boundingBox();
   assert.ok(ruleBounds.x>=0&&ruleBounds.x+ruleBounds.width<=width+1&&ruleBounds.y>=0&&ruleBounds.y+ruleBounds.height<=845);
   await ruleHelp.click();
   assert.equal(await ruleHelp.evaluate(e=>e.closest('details').open),true);
   await page.keyboard.press('Escape');

   running=true;
   await page.reload();if(!await page.locator('.nav-item[data-page="dns"]').isVisible())await page.locator('#menuToggle').click();await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="core"]').click();
   await page.getByText('Настройки DNS применяются службой Core.',{exact:true}).waitFor();
  }finally{await page.close();}
 }
});

test('DNS rule checkboxes persist exclusions and default new servers to allowed',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
 let cfg={enabled:true,listen:'127.0.0.1',port:5353,servers:[{name:'One',protocol:'DoH',address:'https://one.test/dns-query',enabled:true},{name:'Two',protocol:'DoH',address:'https://two.test/dns-query',enabled:true},{name:'Hidden',protocol:'DoH',address:'https://hidden.test/dns-query',enabled:false}],hosts:[],rule_dns_excluded:{}},saved=0;
 try{
  await page.route('**/v1/dns',r=>{if(r.request().method()==='PUT'){cfg=r.request().postDataJSON();saved++;}return r.fulfill({json:{config:cfg,status:{running:true},stats:{}}});});
  await page.goto(baseURL);await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="service"]').click();
  const open=async()=>{const s=page.locator('.dns-service-section>summary').filter({hasText:'DNS для правил'});if(!await s.evaluate(e=>e.parentElement.open))await s.click();};
  await open();
  const first=page.locator('[data-dns-rule-id]').first();const id=await first.getAttribute('data-dns-rule-id');
  const boxes=page.locator('[data-dns-rule-id="'+id+'"]');
  assert.equal(await boxes.count(),2);assert.equal(await boxes.locator('xpath=self::input[not(@checked)]').count(),0);
  await boxes.nth(0).uncheck();await boxes.nth(1).uncheck();await page.locator('#dnsRuleSave').click();
  await page.waitForFunction(()=>document.querySelector('#toastClose'));
  assert.equal(saved,1);assert.deepEqual(cfg.rule_dns_excluded[id],['One','Two']);
  await page.locator('#toastClose').click();await open();assert.equal(await boxes.nth(0).isChecked(),false);assert.equal(await boxes.nth(1).isChecked(),false);
  cfg.servers.push({name:'New',protocol:'DoH',address:'https://new.test/dns-query',enabled:true});
  await page.locator('#dnsRefresh').click();await open();
  assert.equal(await page.locator('[data-dns-rule-id="'+id+'"][value="New"]').isChecked(),true);
  assert.equal(await boxes.nth(0).isChecked(),false);
 }finally{await page.close();}
});

test('DNS catch-all card preserves exclusions independently of selected outbound',async()=>{
 const original=JSON.parse(JSON.stringify(routing)),previousSave=savedRouting;
 const page=await browser.newPage({viewport:{width:1280,height:844}});page.setDefaultTimeout(8000);
 let cfg={enabled:true,servers:[{name:'One',protocol:'DoH',address:'https://one.test/dns-query',enabled:true},{name:'Two',protocol:'DoH',address:'https://two.test/dns-query',enabled:true}],hosts:[]};
 try{
  Object.assign(routing,{enabled:true,default_action:'profile',default_profile_id:'foreign',rules:[{id:'disabled',name:'Hidden',enabled:false,match_type:'domain',values:['domain:hidden.test'],action:'direct'},{id:'named',name:'Моё правило',enabled:true,match_type:'domain',values:['domain:named.test'],action:'profile',profile_id:'foreign'},{id:'rule-unnamed',name:'rule-unnamed',enabled:true,match_type:'domain',values:['domain:unnamed.test'],action:'direct'}]});
  await page.route('**/v1/dns',r=>{if(r.request().method()==='PUT')cfg=r.request().postDataJSON();return r.fulfill({json:{config:cfg,status:{running:true},stats:{}}});});
  await page.goto(baseURL);await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="service"]').click();
  const open=async()=>{const s=page.locator('.dns-service-section>summary').filter({hasText:'DNS для правил'});if(!await s.evaluate(e=>e.parentElement.open))await s.click();};
  await open();const card=page.locator('#dnsDefaultRuleCard'),boxes=card.locator('input');
  assert.deepEqual(await page.locator('.dns-service-rule-heading b').allTextContents(),['Моё правило','Правило 3','По умолчанию']);assert.doesNotMatch(await page.locator('.dns-service-rule-heading').allTextContents().then(x=>x.join(' ')),/foreign/i);assert.equal(await boxes.count(),2);assert.ok(await boxes.nth(0).isChecked());
  await boxes.nth(0).uncheck();await page.locator('#dnsRuleSave').click();
  await page.waitForFunction(()=>document.querySelector('#toastClose'));
  assert.deepEqual(cfg.default_rule_dns_excluded,['One']);assert.equal(Object.keys(cfg.rule_dns_excluded||{}).length,0);
  routing.default_profile_id='torrent';
  await page.reload();await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="service"]').click();await open();
  assert.equal(await card.locator('.dns-service-rule-heading b').innerText(),'По умолчанию');assert.doesNotMatch(await card.innerText(),/torrent/i);assert.equal(await boxes.nth(0).isChecked(),false);assert.equal(await boxes.nth(1).isChecked(),true);
  cfg.servers.push({name:'New',protocol:'DoH',address:'https://new.test/dns-query',enabled:true});
  await page.locator('#dnsRefresh').click();await open();
  assert.equal(await card.locator('input[value="New"]').isChecked(),true);
  assert.equal(await card.locator('input[value="One"]').isChecked(),false);

 }finally{await page.close();for(const k of Object.keys(routing))delete routing[k];Object.assign(routing,original);savedRouting=previousSave;}
});

test('DNS add catalog closes in manual mode, uses theme, and help icons are filled',async()=>{
 for(const width of [1280,390]){
  const page=await browser.newPage({viewport:{width,height:844}});page.setDefaultTimeout(7000);
  try{
   await page.route('**/v1/dns',r=>r.fulfill({json:{config:{enabled:true,servers:[],hosts:[]},status:{running:true},stats:{}}}));
   await page.goto(baseURL);
   if(!await page.locator('.nav-item[data-page="dns"]').isVisible())await page.locator('#menuToggle').click();
   await page.locator('.nav-item[data-page="dns"]').click();await page.locator('[data-dns-tab="service"]').click();
   assert.equal(await page.locator('.dns-core-info').count(),0);
   for(const label of ['Общий DNS','DNS для правил','DNS для доменов']){
    const help=page.locator('[aria-label="Пояснение: '+label+'"]');
    const filled=await help.evaluate(el=>{const s=getComputedStyle(el),p=document.createElement('span');p.style.color='var(--accent)';el.append(p);const ok=s.backgroundColor===getComputedStyle(p).color;p.remove();return ok;});
    assert.ok(filled,label);
   }
   const domain=page.locator('.dns-service-section>summary').filter({hasText:'DNS для доменов'});
   await domain.click();assert.ok((await page.locator('#dnsDomainAdd').boundingBox()).height>=42);
   await page.locator('.dns-service-section>summary').filter({hasText:/^Общий DNS/}).click();
   await page.locator('#dnsAddServer').click();
   const menu=page.locator('#dnsPresetMenu'),toggle=page.locator('#dnsPresetToggle'),search=page.locator('#dnsPresetSearch');
   await toggle.click();await menu.waitFor();
   for(const theme of ['dark','light']){
    await page.evaluate(t=>document.documentElement.dataset.theme=t,theme);
    const style=await search.evaluate(el=>{const s=getComputedStyle(el),p=document.createElement('span');p.style.color='var(--surface2)';el.parentElement.append(p);const bg=getComputedStyle(p).color;p.remove();return {bg:s.backgroundColor,expected:bg,radius:s.borderRadius,scroll:getComputedStyle(el.parentElement).scrollbarWidth};});
    assert.equal(style.bg,style.expected);assert.equal(style.radius,'9px');assert.equal(style.scroll,'thin');
   }
   await search.fill('AdFilter');assert.ok(await menu.locator('[data-dns-preset]:visible').count()>0);
   await page.locator('[data-mode="manual"]').click();await menu.waitFor({state:'hidden'});assert.equal(await toggle.getAttribute('aria-expanded'),'false');assert.ok(await page.locator('#dnsModalName').isVisible());
   await page.locator('[data-mode="list"]').click();assert.equal(await menu.isVisible(),false);
   await toggle.click();await menu.waitFor();await search.press('Escape');await menu.waitFor({state:'hidden'});
   await page.locator('.dns-add-modal [data-close]').click();
  }finally{await page.close();}
 }
});

test('rule diagnostics compact stats and partial overlap card are left aligned',async()=>{
 for(const viewport of [{width:1280,height:800},{width:390,height:700}]){
  const original=JSON.parse(JSON.stringify(routing));
  const page=await browser.newPage({viewport});page.setDefaultTimeout(6000);
  try{
   Object.assign(routing,{enabled:true,rules:[
    {id:'compact-a',name:'Direct',enabled:true,match_type:'domain',values:['domain:example.test'],action:'direct'},
    {id:'compact-b',name:'Russia',enabled:true,match_type:'domain',values:['domain:example.test','domain:other.test'],action:'profile',profile_id:'foreign'}]});
   await page.route('**/v1/routing/diagnostics',r=>r.fulfill({json:{state:'checked',checked_rules:2,geo_expanded:25,findings:[{earlier_id:'compact-a',later_id:'compact-b',earlier_position:1,later_position:2,kind:'partial_domains',different_target:true,covered_domains:606,total_domains:1428,examples:['domain:a.example.test','domain:b.example.test','domain:c.example.test','domain:d.example.test']}]}}));
   await page.goto(baseURL);await page.locator('#ruleDiagnosticsButton').click();
   const dialog=page.locator('#ruleDiagnosticsDialog');
   await dialog.getByText('Частичное перекрытие доменов',{exact:true}).waitFor();
   const result=await dialog.evaluate(el=>{
    const stats=el.querySelector('.rule-diag-stats'),ps=[...stats.children],card=el.querySelector('article.rule-diag-finding'),items=[...card.children],style=getComputedStyle(card);
    const rect=e=>e.getBoundingClientRect();
    return {statGap:rect(ps[1]).top-rect(ps[0]).bottom,cardGap:style.rowGap,align:items.map(e=>getComputedStyle(e).textAlign),left:items.map(e=>rect(e).left),padding:items.filter(e=>e.matches('p')).map(e=>getComputedStyle(e).padding),height:rect(card).height,dialogHeight:rect(el).height,sections:[...el.children,...el.querySelector('.rule-diag-body').children].map(e=>[e.className,rect(e).height,getComputedStyle(e).margin,getComputedStyle(e).fontSize]),overflow:el.scrollWidth>el.clientWidth+1};
   });
   assert.equal(await dialog.locator('.rule-diag-body > p.muted-note').evaluate(e=>getComputedStyle(e).fontSize),'16px');
   assert.equal(await dialog.locator('.rule-diag-body > p.muted-note').evaluate(e=>getComputedStyle(e).lineHeight),'24px');
   const typography=await dialog.locator('.rule-diag-stats p, .rule-diag-finding > *, .rule-diag-status').evaluateAll(items=>items.map(e=>[getComputedStyle(e).fontSize,getComputedStyle(e).lineHeight]));
   assert.equal(typography.length,9);
   assert.ok(typography.every(([font,line])=>font==='16px'&&line==='24px'),JSON.stringify(typography));
   assert.ok(Math.abs(result.statGap)<1,JSON.stringify(result));assert.equal(result.cardGap,'2px');assert.ok(result.align.every(x=>x==='left'));assert.ok(result.left.every(x=>Math.abs(x-result.left[0])<1));assert.ok(result.padding.every(x=>x==='0px'));assert.equal(result.overflow,false);
   if(viewport.width===1280){assert.ok(result.height<300,JSON.stringify(result));assert.ok(result.dialogHeight<=680,JSON.stringify(result));}
   await dialog.getByRole('button',{name:'Закрыть',exact:true}).click();await dialog.waitFor({state:'detached'});
  }finally{await page.close();for(const key of Object.keys(routing))delete routing[key];Object.assign(routing,original);}
 }
});

test('GeoData download channel saves a profile, survives reload and is sent with preset request',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:900}});page.setDefaultTimeout(7000);
 try{
  savedGeoDownloadChannel={mode:'direct'};
  let captured;
  await page.route('**/v1/geodata/preset-update*',r=>{
   if(r.request().method()==='POST')captured=r.request().postDataJSON();
   return r.fulfill({json:{id:'geo-channel-test',phase:'finished',done:true,result:'installed'}});
  });
  const open=async()=>{await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();await page.locator('.nav-item[data-page="hydra"]').click();const summary=page.locator('[data-hydra-section="geo"] > summary');if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();await page.waitForFunction(()=>document.querySelector('#geoDownloadUseProxy')&&!document.querySelector('#geoDownloadUseProxy').disabled);};
  await open();
  const toggle=page.getByRole('switch',{name:'Использовать подключение для загрузки Geo-файлов'});
  assert.equal(await toggle.isChecked(),false);
  assert.equal(await page.locator('#geoDownloadProfile').count(),0);
  assert.ok(await page.locator('#geoDownloadChannel').evaluate(el=>el.previousElementSibling?.id==='geoStatusError'));
  await toggle.check();
  await page.locator('#geoDownloadProfileTrigger').click();
  await page.locator('#geoDownloadProfileMenu').getByRole('option',{name:/foreign/i}).click();
  await page.locator('#geoDownloadSave').click();
  await page.waitForFunction(()=>document.querySelector('#geoDownloadSave').disabled);
  await page.waitForFunction(()=>document.querySelector('#geoDownloadStatus').textContent.includes('Сохранённый канал:'));
  assert.deepEqual(savedGeoDownloadChannel,{mode:'socks5',profile_id:'foreign'});
  await open();
  assert.equal(await toggle.isChecked(),true);
  assert.equal(await page.locator('#geoDownloadProfile').inputValue(),'foreign');
  await page.locator('#geoAdd').click();
  await page.locator('[data-preset-open="0"]').click();
  await page.waitForFunction(()=>document.querySelector('[data-preset-operation="0"] [data-load-status]').textContent.includes('Новая версия загружена'));
  assert.deepEqual(captured,{name:'Geo-Aggregator',download_channel:{mode:'socks5',profile_id:'foreign'}});
  await page.waitForFunction(()=>!document.querySelector('[data-preset-open="0"]').disabled);
  await page.locator('#geoListClose').click();
  await page.locator('#geoListModal').waitFor({state:'detached'});
  await page.setViewportSize({width:390,height:844});
  assert.ok(await page.locator('.geo-download-settings').evaluate(el=>el.scrollWidth<=el.clientWidth+1));
  await toggle.uncheck();
  assert.equal(await page.locator('#geoDownloadProfile').count(),0);
  await page.locator('#geoDownloadSave').click();
  await page.waitForFunction(()=>document.querySelector('#geoDownloadStatus')?.textContent.includes('Сохранённый канал: Напрямую')&&!document.querySelector('#geoDownloadStatus')?.textContent.includes('есть несохранённые изменения'));
  assert.deepEqual(savedGeoDownloadChannel,{mode:'direct',profile_id:''});
  await page.setViewportSize({width:1280,height:900});
  await open();
  assert.equal(await toggle.isChecked(),false);
 }finally{savedGeoDownloadChannel={mode:'direct'};await page.close();}
});

test('GeoData options scroll with themed custom list and support keyboard selection',async()=>{
 for(const theme of ['dark','light']){
  const page=await browser.newPage({viewport:{width:1280,height:900}});page.setDefaultTimeout(7000);
  try{
   savedGeoDownloadChannel={mode:'direct'};
   await page.addInitScript(t=>localStorage.setItem('hr-theme',t),theme);
   await page.route('**/v1/profiles',r=>r.request().method()==='GET'?r.fulfill({json:{profiles:[...profiles,...Array.from({length:16},(_,i)=>({...profiles[0],id:'fixture-'+i,port:16100+i}))]}}):r.continue());
   await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();await page.locator('.nav-item[data-page="hydra"]').click();
   const summary=page.locator('[data-hydra-section="geo"] > summary');if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
   const toggle=page.getByRole('switch',{name:'Использовать подключение для загрузки Geo-файлов'});await toggle.check();
   const trigger=page.locator('#geoDownloadProfileTrigger');await trigger.click();
   const menu=page.locator('#geoDownloadProfileMenu');await menu.waitFor({state:'visible'});
   const info=await menu.evaluate(el=>({scroll:el.scrollHeight>el.clientHeight,color:getComputedStyle(el).scrollbarColor, width:getComputedStyle(el).scrollbarWidth, background:getComputedStyle(el).backgroundColor}));
   assert.equal(info.scroll,true);assert.equal(info.width,'thin');assert.notEqual(info.color,'auto');assert.notEqual(info.background,'rgba(0, 0, 0, 0)');
   await page.keyboard.press('End');assert.ok(await menu.evaluate(el=>el.scrollTop>0));
   await page.keyboard.press('Enter');assert.equal(await page.locator('#geoDownloadProfile').inputValue(),'fixture-15');
   assert.equal(await trigger.getAttribute('aria-expanded'),'false');
   await trigger.focus();await page.keyboard.press('ArrowDown');await menu.waitFor({state:'visible'});await page.keyboard.press('Escape');assert.equal(await trigger.getAttribute('aria-expanded'),'false');
  }finally{savedGeoDownloadChannel={mode:'direct'};await page.close();}
 }
});

test('Geo-Aggregator explicit standard-base loading requires confirmation and preserves selected SOCKS5',async()=>{
 const page=await browser.newPage({viewport:{width:1280,height:900}});page.setDefaultTimeout(7000);
 try{
  savedGeoDownloadChannel={mode:'socks5',profile_id:'foreign'};
  let captured,activated=false,accept=false;
  await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:activated,extra_install_ready:true,base_source:activated?'Geo-Aggregator':'',assets:[{name:'geoip.dat',available:activated,sha256:activated?'a'.repeat(64):''},{name:'geosite.dat',available:true,sha256:'b'.repeat(64)}],extra_assets:[]}}));
  await page.route('**/v1/geodata/preset-update*',r=>{
   if(r.request().method()==='POST'){
    captured=r.request().postDataJSON();activated=true;
   }
   return r.fulfill({json:{id:'fixture-base',phase:'finished',done:true,result:'activated'}});
  });
  page.on('dialog',d=>accept?d.accept():d.dismiss());
  await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();await page.locator('.nav-item[data-page="hydra"]').click();
  const summary=page.locator('[data-hydra-section="geo"] > summary');if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
  await page.waitForFunction(()=>document.querySelector('#geoDownloadUseProxy')?.checked&&!document.querySelector('#geoDownloadUseProxy')?.disabled);
  await page.locator('#geoAdd').click();
  const button=page.getByRole('button',{name:'Загрузить как основные'});
  await button.click();assert.equal(captured,undefined);
  accept=true;await button.click();
  await page.getByText('Базы обновлены и применены',{exact:true}).waitFor();
  assert.deepEqual(captured,{name:'Geo-Aggregator',download_channel:{mode:'socks5',profile_id:'foreign'},activate_base:true});
  await button.waitFor({state:'hidden'});
 }finally{savedGeoDownloadChannel={mode:'direct'};await page.close();}
});

test('GeoData source deletion uses explicit confirmation and protects active bases', async()=>{
 const page=await browser.newPage({viewport:{width:390,height:900}});page.setDefaultTimeout(7000);
 const file='hr-geosite-Other-'+'c'.repeat(64)+'.dat',dup='hr-geosite-Geo-Aggregator-'+'b'.repeat(64)+'.dat';let extras=[{name:file,source:'Other',kind:'geosite',available:true,tags:2,sha256:'c'.repeat(64),deletable:false,delete_reason:'Категории используются в правилах'},{name:dup,source:'Geo-Aggregator',kind:'geosite',available:true,tags:1493,sha256:'b'.repeat(64),deletable:true}],posted=[];
 try{
 await page.route('**/v1/geodata/status',r=>r.fulfill({json:{ready:true,base_source:'Geo-Aggregator',base_in_use:true,extra_install_ready:true,assets:[{name:'geoip.dat',available:true,tags:310,sha256:'a'.repeat(64)},{name:'geosite.dat',available:true,tags:1493,sha256:'b'.repeat(64)}],extra_assets:extras}}));
 await page.route('**/v1/geodata/catalog',r=>r.fulfill({json:{sources:[]}}));
 await page.route('**/v1/geodata/delete-extra',async r=>{const body=r.request().postDataJSON();posted.push(body);extras=extras.filter(a=>!body.files.includes(a.name));await r.fulfill({json:{deleted:body.files.length}});});
 await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();await page.locator('#menuToggle').click();await page.locator('.nav-item[data-page="hydra"]').click();
 const summary=page.locator('[data-hydra-section="geo"] > summary');if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();
 const card=name=>page.locator('#geoSources .geo-source-card').filter({has:page.getByText(name,{exact:true})});
 const button=card('Other').getByRole('button',{name:'Удалить',exact:true});await button.waitFor();assert.equal(await button.isDisabled(),true);assert.match(await button.getAttribute('title'),/Категории используются/);const reason=card('Other').locator('.geo-delete-info'),tip=reason.locator('[role=tooltip]');await reason.hover();await tip.waitFor({state:'visible'});assert.equal(await tip.innerText(),'Нельзя удалить, так как категории данной базы уже используются в правилах маршрутизации');assert.equal(await tip.evaluate(el=>{const r=el.getBoundingClientRect();return r.left>=0&&r.right<=window.innerWidth}),true);extras[0].deletable=true;delete extras[0].delete_reason;await page.locator('#geoReload').click();await page.waitForFunction(()=>!document.querySelector('[data-geo-delete=Other]')?.disabled);assert.equal(await reason.count(),0);
 page.once('dialog',d=>d.dismiss());await button.click();assert.deepEqual(posted,[]);
 page.once('dialog',d=>d.accept());await button.click();await card('Other').waitFor({state:'hidden'});assert.deepEqual(posted,[{files:[file]}]);
 const active=card('Geo-Aggregator');page.once('dialog',d=>{assert.match(d.message(),/Активные GeoIP и GeoSite сохранятся/);return d.accept();});await active.getByRole('button',{name:'Удалить',exact:true}).click();
 await page.waitForFunction(()=>document.querySelector('[data-geo-delete="Geo-Aggregator"]')?.disabled&&document.querySelectorAll('#geoSources .geo-source-asset').length===2);
 assert.deepEqual(posted,[{files:[file]},{files:[dup]}]);assert.match(await active.innerText(),/Активные файлы/);await active.locator('.geo-delete-info').hover();assert.equal(await active.locator('[role=tooltip]').innerText(),'Нельзя удалить, так как категории данной базы уже используются в правилах маршрутизации');
 assert.equal(await active.evaluate(el=>el.scrollWidth<=el.clientWidth+1),true);
 }finally{await page.close();}
});

test('GeoData ready tab information is visible on icon hover and keyboard focus in both themes',async()=>{
 for(const theme of ['dark','light']){
  const page=await browser.newPage({viewport:{width:390,height:900}});page.setDefaultTimeout(7000);
  try{
   await page.addInitScript(t=>localStorage.setItem('hr-theme',t),theme);
   await page.goto(baseURL);await page.getByText('API подключён',{exact:true}).waitFor();await page.locator('#menuToggle').click();await page.locator('.nav-item[data-page="hydra"]').click();
   const summary=page.locator('[data-hydra-section="geo"] > summary');if(!(await summary.evaluate(el=>el.parentElement.open)))await summary.click();await page.locator('#geoAdd').click();
   const button=page.getByRole('button',{name:'Готовый',exact:true});const icon=button.locator('.geo-preset-info');const tip=page.locator('#geoPresetTooltip');
   assert.equal(await icon.innerText(),'!');assert.equal(await tip.textContent(),'Публичные базы с GitHub');assert.equal(await tip.isVisible(),false);
   await icon.hover();await tip.waitFor({state:'visible'});assert.equal(await tip.innerText(),'Публичные базы с GitHub');assert.equal(await tip.evaluate(el=>{const r=el.getBoundingClientRect();return r.left>=0&&r.right<=window.innerWidth}),true);
   await page.locator('#geoCustomTab').hover();await tip.waitFor({state:'hidden'});
   await page.locator('#geoListClose').focus();await page.keyboard.press('Tab');assert.equal(await button.evaluate(el=>el===document.activeElement),true);await tip.waitFor({state:'visible'});
   await page.locator('#geoCustomTab').click();assert.equal(await page.locator('#geoListForm').isVisible(),true);await button.click();assert.equal(await page.locator('#geoPresetRows').isVisible(),true);
  }finally{await page.close();}
 }
});
