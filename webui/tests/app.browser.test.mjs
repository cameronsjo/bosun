// Regression tests that drive the real app in Chromium with /api mocked.
// Playwright is not a dependency of this package: the tests skip when it cannot
// be resolved. Run from webui/: node --test 'tests/*.test.*'
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, beforeEach, afterEach, describe, it } from 'node:test';
import { createServer } from 'vite';

let chromium;
try {
  ({ chromium } = createRequire(import.meta.url)('playwright'));
} catch {
  // Reported as a skip below.
}

const STATUS = { health: 'healthy', state: 'idle', uptime: '1h', uptime_seconds: 3600 };
const container = (name) => ({
  id: `${name}-0123456789ab`, name, image: `${name}:1`, state: 'running', status: 'Up', created: '',
});
const FLEET = {
  containers: [container('alpha'), container('bravo')],
  summary: { total: 2, running: 2, stopped: 0, unhealthy: 0 },
};
const json = (body) => ({ status: 200, contentType: 'application/json', body: JSON.stringify(body) });
const denied = (status) => ({ status, contentType: 'text/plain', body: 'Authorization required\n' });

describe('webui', { skip: chromium ? false : 'playwright is not installed' }, () => {
  let server, browser, page, url;
  // Each handler returns a fulfil object, or a promise of one.
  let handlers, calls;

  before(async () => {
    server = await createServer({ logLevel: 'error', server: { port: 0, host: '127.0.0.1' } });
    await server.listen();
    url = `http://127.0.0.1:${server.httpServer.address().port}/`;
    browser = await chromium.launch();
  });
  after(async () => {
    await browser?.close();
    await server?.close();
  });

  beforeEach(async () => {
    calls = { status: 0, containers: 0, logs: [] };
    handlers = {
      status: () => json(STATUS),
      containers: () => json(FLEET),
      logs: (name) => json({ container: name, lines: 100, logs: `log of ${name}` }),
    };
    page = await browser.newPage();
    await page.route(/fonts\.googleapis\.com/, (route) => route.abort());
    await page.route(/\/api\//, async (route) => {
      const { pathname } = new URL(route.request().url());
      const logs = pathname.match(/^\/api\/containers\/([^/]+)\/logs$/);
      let reply;
      if (logs) {
        calls.logs.push(logs[1]);
        reply = await handlers.logs(logs[1]);
      } else {
        const key = pathname === '/api/status' ? 'status' : 'containers';
        calls[key]++;
        reply = await handlers[key]();
      }
      // The page may have cancelled the request already.
      await route.fulfill(reply).catch(() => {});
    });
    // Lets a test jump ahead to the next poll.
    await page.clock.install();
  });
  afterEach(() => page.close());

  const nav = (name) => page.getByRole('navigation').getByRole('button', { name }).click();
  const header = () => page.getByRole('banner');

  for (const status of [401, 403]) {
    it(`shows an authentication error, not "Online", on ${status}`, async () => {
      handlers.status = handlers.containers = () => denied(status);
      await page.goto(url);
      await page.getByText(`HTTP ${status}`).first().waitFor({ timeout: 5000 });
      await header().getByText('Unauthorized', { exact: true }).waitFor({ timeout: 5000 });
      assert.equal(await header().getByText('Online', { exact: true }).count(), 0);
      assert.equal(await page.getByText('Daemon Offline').count(), 0);

      await nav('Fleet');
      await page.getByText('Fleet unavailable').waitFor({ timeout: 5000 });
      assert.equal(await page.getByText('No vessels found').count(), 0);
      assert.equal(await page.getByText('0 vessels').count(), 0);
    });
  }

  it('reports a failing container list while status still works', async () => {
    handlers.containers = () => ({ status: 500, body: 'docker is down' });
    await page.goto(url);
    await page.getByRole('alert').getByText('docker is down').waitFor({ timeout: 5000 });
    await nav('Fleet');
    await page.getByRole('alert').getByText('docker is down').waitFor({ timeout: 5000 });
  });

  it('does not print a proxy HTML error page', async () => {
    handlers.containers = () => ({ status: 502, contentType: 'text/html', body: '<html>Bad Gateway</html>' });
    await page.goto(url);
    await page.getByRole('alert').getByText('Request failed (HTTP 502)').waitFor({ timeout: 5000 });
    assert.equal(await page.getByText('Bad Gateway').count(), 0);
  });

  it('goes offline and polls again when a request never settles', async () => {
    await page.goto(url);
    await page.getByText('healthy', { exact: true }).waitFor();
    await page.waitForLoadState('networkidle');
    calls.status = 0;
    handlers.status = () => new Promise(() => {});
    await page.clock.runFor(5000);
    await page.waitForTimeout(200);
    assert.equal(calls.status, 1);
    await page.clock.runFor(95_000);
    await page.getByText('Daemon Offline').waitFor({ timeout: 5000 });
    handlers.status = () => json(STATUS);
    await page.clock.runFor(5000);
    await header().getByText('Online', { exact: true }).waitFor({ timeout: 5000 });
  });

  it('polls on browsers without AbortSignal.any', async () => {
    await page.addInitScript(() => { delete AbortSignal.any; });
    await page.goto(url);
    await page.getByText('healthy', { exact: true }).waitFor({ timeout: 5000 });
    assert.equal(await page.getByText('Daemon Offline').count(), 0);
  });

  it('clears the authentication error once a poll succeeds', async () => {
    handlers.status = handlers.containers = () => denied(401);
    await page.goto(url);
    await header().getByText('Unauthorized', { exact: true }).waitFor({ timeout: 5000 });
    handlers.status = () => json(STATUS);
    handlers.containers = () => json(FLEET);
    await page.clock.runFor(5000);
    await header().getByText('Online', { exact: true }).waitFor({ timeout: 5000 });
    await page.getByRole('alert').first().waitFor({ state: 'detached', timeout: 5000 });
  });

  it('keeps and dates the last known fleet when access is lost', async () => {
    await page.goto(url);
    await nav('Fleet');
    await page.getByText('2 vessels in the fleet').waitFor();
    handlers.status = handlers.containers = () => denied(401);
    await page.clock.runFor(5000);
    await page.getByText('Showing data from').waitFor({ timeout: 5000 });
    await page.getByText('Last update:').waitFor({ timeout: 5000 });
    assert.equal(await page.getByText('2 vessels in the fleet').count(), 1);
  });

  it('lets a manual retry replace a poll that is still in flight', async () => {
    handlers.status = () => denied(401);
    await page.goto(url);
    await header().getByText('Unauthorized', { exact: true }).waitFor({ timeout: 5000 });
    let release;
    const slow = new Promise((resolve) => { release = resolve; });
    await page.waitForLoadState('networkidle');
    calls.status = 0;
    handlers.status = () => slow.then(() => denied(401));
    await page.clock.runFor(5000);
    await page.waitForTimeout(200);
    assert.equal(calls.status, 1);
    handlers.status = () => json(STATUS);
    await page.getByRole('button', { name: 'Retry' }).click();
    await header().getByText('Online', { exact: true }).waitFor({ timeout: 5000 });
    release();
    await page.waitForTimeout(300);
    assert.equal(await header().getByText('Online', { exact: true }).count(), 1);
  });

  it('polls /api/status once per interval on the dashboard', async () => {
    await page.goto(url);
    await page.getByText('healthy', { exact: true }).waitFor();
    // StrictMode mounts twice in the dev server, so count from a settled page.
    await page.waitForLoadState('networkidle');
    calls.status = 0;
    await page.clock.runFor(5000);
    await page.waitForLoadState('networkidle');
    await page.waitForTimeout(200);
    assert.equal(calls.status, 1);
  });

  it('does not stack polls while the daemon is slow', async () => {
    await page.goto(url);
    await page.getByText('healthy', { exact: true }).waitFor();
    await page.waitForLoadState('networkidle');
    calls.status = 0;
    let release;
    const slow = new Promise((resolve) => { release = resolve; });
    handlers.status = () => slow.then(() => json(STATUS));
    for (let i = 0; i < 4; i++) {
      await page.clock.runFor(5000);
      await page.waitForTimeout(100);
    }
    const stacked = calls.status;
    release();
    assert.equal(stacked, 1);
  });

  it('ignores a slow log response for a container no longer selected', async () => {
    let release;
    const slow = new Promise((resolve) => { release = resolve; });
    handlers.logs = async (name) => {
      if (name === 'alpha') await slow;
      return json({ container: name, lines: 100, logs: `log of ${name}` });
    };
    await page.goto(url);
    await nav("Ship's Log");
    await page.locator('#container-select option', { hasText: 'bravo' }).waitFor({ state: 'attached' });
    await page.selectOption('#container-select', 'bravo');
    await page.getByText('log of bravo').waitFor({ timeout: 5000 });
    release();
    await page.waitForTimeout(300);
    assert.equal(await page.locator('pre').innerText(), 'log of bravo');
  });

  it('ignores a slow refresh for a container no longer selected', async () => {
    await page.goto(url);
    await nav("Ship's Log");
    await page.getByText('log of alpha').waitFor();
    let release;
    const slow = new Promise((resolve) => { release = resolve; });
    handlers.logs = async (name) => {
      if (name === 'alpha') await slow;
      return json({ container: name, lines: 100, logs: `new log of ${name}` });
    };
    await page.getByRole('button', { name: 'Refresh' }).click();
    await page.selectOption('#container-select', 'bravo');
    await page.getByText('new log of bravo').waitFor({ timeout: 5000 });
    release();
    await page.waitForTimeout(300);
    assert.equal(await page.locator('pre').innerText(), 'new log of bravo');
  });

  it('does not refetch the container list when a container is selected', async () => {
    await page.goto(url);
    await nav("Ship's Log");
    await page.getByText('log of alpha').waitFor();
    await page.waitForLoadState('networkidle');
    calls.containers = 0;
    await page.selectOption('#container-select', 'bravo');
    await page.getByText('log of bravo').waitFor();
    await page.waitForTimeout(200);
    assert.equal(calls.containers, 0);
  });
});
