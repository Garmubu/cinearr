"""Discover with a TMDB that takes 120 ms to answer: the titles before the
posters, the series then the people ready behind the films, everything at once
after a restart.
Starts bin/e2e itself. -times only prints the times (to compare two versions)."""
import base64, json, subprocess, sys, time, urllib.request
from playwright.sync_api import sync_playwright

BASE = 'http://127.0.0.1:7980/'
TIMES = '-times' in sys.argv
PNG = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==')
# what the page shows, and when (ms since its opening or the last mark)
WATCH = """
window.seen = {}; window.mark = 0; window.shift = 0;
window.look = () => {
  const now = performance.now() - window.mark, s = window.seen;
  const cards = document.querySelectorAll('#disc .poster').length, wait = document.querySelectorAll('#disc [data-wait]').length;
  if (cards && s.titles === undefined) { s.titles = Math.round(now); s.waiting = wait; }
  if (cards && !wait && s.posters === undefined) s.posters = Math.round(now);
};
new MutationObserver(window.look).observe(document, { childList: true, subtree: true, attributes: true });
new PerformanceObserver((l) => l.getEntries().forEach((e) => { if (window.seen.titles !== undefined) window.shift += e.value; })).observe({ type: 'layout-shift', buffered: true });
"""


class App:
    def __init__(self, *args):
        self.p = subprocess.Popen(['bin/e2e', '-slow-tmdb', '120ms', *args], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
        for line in self.p.stdout:
            if line.startswith('E2E '):
                self.info = json.loads(line[4:])
                break
        for _ in range(100):
            try:
                self.api('GET', '/status'); break
            except OSError:
                time.sleep(.05)

    def api(self, method, path, body=None):
        r = urllib.request.Request(BASE + 'api' + path, method=method, headers={'X-Cinearr': '1', 'Content-Type': 'application/json'},
                                   data=json.dumps(body).encode() if body is not None else None)
        return json.load(urllib.request.urlopen(r))

    def asked(self):
        return int(urllib.request.urlopen(self.info['tmdb'] + '/_asked').read())

    def settle(self):
        """Waits for the end of the requests to TMDB; how many there were."""
        n, last = 0, time.time()
        while time.time() - last < 1.5:  # the requests made ahead come in bursts
            time.sleep(.1)
            if (k := self.asked()):
                n, last = n + k, time.time()
        return n

    def settings(self, **kw):
        s = self.api('GET', '/settings'); s.update(kw); self.api('PUT', '/settings', s)

    def stop(self):
        self.p.terminate(); self.p.wait()


def visit(browser, errors):
    pg = browser.new_page(viewport={'width': 1400, 'height': 900})
    pg.add_init_script(WATCH)
    pg.route('https://image.tmdb.org/**', lambda r: r.fulfill(body=PNG, content_type='image/png'))
    pg.on('pageerror', lambda e: errors.append(str(e)))
    pg.on('console', lambda m: m.type == 'error' and errors.append(m.text))
    pg.goto(BASE + '#/discover')
    return pg


def times(pg):
    pg.wait_for_selector('#disc .poster')
    for _ in range(300):
        s = pg.evaluate('window.seen')
        if 'posters' in s:
            return s
        time.sleep(.05)
    raise AssertionError('posters still waiting')


def series(pg):
    pg.evaluate("() => { window.seen = {}; window.mark = performance.now(); document.querySelector('[data-act=disc-kind][data-kind=tv]').click(); }")
    pg.wait_for_selector('#disc .poster[data-kind=tv]')
    return times(pg)


def people(pg):
    pg.evaluate("() => { window.seen = {}; window.mark = performance.now(); document.querySelector('[data-act=disc-kind][data-kind=person]').click(); }")
    pg.wait_for_selector('#disc .person-card')
    assert pg.locator('#disc .drow').count() == 3 and pg.locator('#disc .person-card').count() == 30
    assert 'Known film of' in pg.inner_text('#disc .person-card')
    return times(pg)


def posters(pg):
    return pg.evaluate("() => Object.fromEntries([...document.querySelectorAll('#disc .poster')].map((c) => [c.dataset.id, c.querySelector('img') ? c.querySelector('img').src.split('/').pop() : null]))")


def boxes(pg):
    return pg.evaluate("() => [...document.querySelectorAll('#disc .poster')].map((c) => { const r = c.getBoundingClientRect(); return [r.x, r.y, r.width, r.height]; })")


errors, out = [], {}
with sync_playwright() as p:
    browser = p.chromium.launch()
    app = App()
    try:
        app.settings(setupDone=True, uiLanguage='fr', language='fr-FR')
        app.asked()
        pg = visit(browser, errors)
        if not TIMES:
            # the titles, with an empty place for each poster
            pg.wait_for_selector('#disc .poster[data-wait]')
            before = boxes(pg)
            assert len(before) == 70, len(before)
            assert not pg.query_selector('#disc .poster[data-wait] img, #disc .poster[data-wait] .noimg'), 'translated poster shown first'
        out['first visit'] = times(pg)
        if not TIMES:
            assert out['first visit']['waiting'] >= 60, out
            assert boxes(pg) == before and pg.evaluate('window.shift') == 0, 'the page moved'
            # the original posters; the translated one when there is none, or on an error
            for id, src in posters(pg).items():
                assert src == ('fr-%s.jpg' if id[-1] == '9' or id == '1008' else 'ja-%s.jpg') % id, (id, src)
        n = app.settle()
        if not TIMES:
            # 15 lists and 130 posters, once each; the 2 in error may be asked by the page too. Then the
            # people: the credits of 20 titles, and 30 people
            assert 195 <= n <= 197, n
        out['switch to the series'] = series(pg)
        if not TIMES:
            assert out['switch to the series']['titles'] < 300 and out['switch to the series']['waiting'] <= 1, out
            # a search that has not started yet is left with the page
            pg.fill('#lookup', 'Film')
            pg.click('[data-act=disc-kind][data-kind=movie]')
            time.sleep(.6)
            assert pg.query_selector('#disc .drow') and not pg.query_selector('#disc-grid'), 'search of the page left'
            app.asked()
            out['switch to the people'] = people(pg)
            assert out['switch to the people']['titles'] < 300 and app.settle() == 0, out
        pg.close()
        app.settle()
        app.stop()

        # another launch
        app = App('-keep')
        app.asked()
        pg = visit(browser, errors)
        out['visit after a restart'] = times(pg)
        if not TIMES:
            got = posters(pg)
            assert len(got) == 70 and got['1000'] == 'ja-1000.jpg' and out['visit after a restart']['waiting'] <= 1, (got, out)
            out['people after a restart'] = people(pg)
        pg.close()
        out['requests after a restart'] = n = app.settle()
        if not TIMES:
            assert n <= 4, n  # nothing but the 2 posters in error
    finally:
        app.stop()
    browser.close()
for k, v in out.items():
    print(f'{k}: {v}')
if not TIMES:
    errors = [e for e in errors if 'Failed to load resource' not in e]
    assert not errors, errors
    print('DISCOVER OK')
