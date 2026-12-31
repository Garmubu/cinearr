"""Discover with a TMDB that takes 120 ms to answer: the titles before the
posters, each row as soon as it is known and none of them moving, the series
then the people ready behind the films, everything at once after a restart.
Starts bin/e2e itself. -times only prints the times (to compare two versions)."""
import base64, sys, time, urllib.parse
from playwright.sync_api import sync_playwright
from app import App as Harness, BASE

TIMES = '-times' in sys.argv
PNG = base64.b64decode('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg==')
# what the page shows, and when (ms since its opening or the last mark): the first row, the posters of
# the three rows on screen, the last row, then all the posters
WATCH = """
window.seen = {}; window.mark = 0; window.shift = 0;
window.look = () => {
  const s = window.seen, wait = document.querySelectorAll('#disc [data-wait]').length;
  const rows = [...document.querySelectorAll('#disc .drow')].filter((r) => r.querySelector('.poster[data-id], .person-card'));
  const last = rows.length && rows.length >= ({ movie: 19, tv: 17, person: 4 })[discoverKind], screen = rows.slice(0, 3);
  const note = (name, now) => { if (now && s[name] === undefined) s[name] = Math.round(performance.now() - window.mark); };
  if (rows.length && s.first === undefined) s.waiting = wait;
  note('first', rows.length);
  note('screen', screen.length === 3 && !screen.some((r) => r.querySelector('[data-wait]')));
  note('last', last);
  note('posters', last && !wait);
};
new MutationObserver(window.look).observe(document, { childList: true, subtree: true, attributes: true });
// what moves once there is a row, but for the wheel, which goes below the rows
new PerformanceObserver((l) => l.getEntries().forEach((e) => { if (window.seen.first !== undefined && e.sources.some((x) => x.node && x.node.id !== 'disc-rest')) window.shift += e.value; })).observe({ type: 'layout-shift', buffered: true });
"""


class App(Harness):
    def __init__(self, *args):
        super().__init__('-slow-tmdb', '120ms', *args)

    def asked(self):
        return int(self.tmdb('/_asked'))

    def rule(self, match, ms=0, status=0):
        """What happens to the requests that hold a text."""
        self.tmdb('/_rule?' + urllib.parse.urlencode({'match': match, 'ms': ms, 'status': status}))

    def settle(self):
        """Waits for the end of the requests to TMDB; how many there were."""
        n, last = 0, time.time()
        while time.time() - last < 1.5:  # the requests made ahead come in bursts
            time.sleep(.1)
            if (k := self.asked()):
                n, last = n + k, time.time()
        return n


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
    assert pg.locator('#disc .drow').count() == 4 and pg.locator('#disc .person-card').count() == 40
    assert 'Known film of' in pg.inner_text('#disc .person-card')
    return times(pg)


def rest(pg):
    """The rows below the first ones, once they are there with their posters."""
    for _ in range(300):
        if pg.locator('#disc .drow').count() == 19 and not pg.query_selector('#disc [data-wait], #disc .spinner'):
            return
        time.sleep(.05)
    raise AssertionError('other rows still waiting')


def posters(pg):
    return pg.evaluate("() => Object.fromEntries([...document.querySelectorAll('#disc .poster[data-id]')].map((c) => [c.dataset.id, c.querySelector('img') ? c.querySelector('img').src.split('/').pop() : null]))")


def boxes(pg):
    """The place of each card, and of each row."""
    return pg.evaluate("""() => { const top = document.querySelector('#disc').getBoundingClientRect().top;
      return Object.fromEntries([...document.querySelectorAll('#disc .drow, #disc .drow [data-id]')].map((c) => { const r = c.getBoundingClientRect();
        return [(c.dataset.key || c.closest('.drow').dataset.key + ' ' + c.dataset.id), [r.x, r.y - top, r.width, r.height]]; })); }""")


def slow_rows(browser):
    """A row that TMDB takes long to give, another that it does not: the others
    do not wait, and none of them moves."""
    global app
    app = App()
    app.settings(setupDone=True, uiLanguage='fr', language='fr-FR')
    app.rule('with_genres=16', ms=3000)  # the animation, third row
    app.rule('with_genres=35', status=500)  # the comedies, fourth one
    pg = visit(browser, errors)
    state = lambda: pg.evaluate("""() => { const rows = [...document.querySelectorAll('#disc .drow')], keys = (sel) => rows.filter((r) => r.querySelector(sel)).map((r) => r.dataset.key);
      return { rows: rows.map((r) => r.dataset.key), shown: keys('[data-id], .person-card'), waiting: keys('.spinner'), error: keys('[data-act=row-retry]'), wheel: !!document.querySelector('#disc-rest .spinner') }; }""")
    def until(what, test, timeout=15):
        for _ in range(int(timeout / .02)):
            s = state()
            if test(s):
                return s
            time.sleep(.02)
        raise AssertionError((what, state()))
    films = 'top action animation comedy fantasy horror thriller scifi drama romance crime mystery family war history western music documentary tvmovie'.split()
    steady = lambda before: {k: v for k, v in boxes(pg).items() if k in before} == before or pg.evaluate('window.shift')
    s = until('no first row', lambda s: s['shown'])
    assert len(s['shown']) < 17 and s['rows'] == films[:len(s['rows'])], s
    # all but two: the slow one has its name and its wheel, the other its message, at their place
    s = until('the slow row holds the others', lambda s: len(s['shown']) == 17, 2.5)
    assert s == {'rows': films, 'shown': [k for k in films if k not in ('animation', 'comedy')], 'waiting': ['animation'], 'error': ['comedy'], 'wheel': True}, s
    assert pg.inner_text('.drow[data-key=animation] h2').strip() == 'Animation' and 'HTTP 500' in pg.inner_text('.drow[data-key=comedy]')
    pg.screenshot(path='e2e-shots/50-discover-slow-row.png')
    before = boxes(pg); heights = {round(before[k][3]) for k in films}
    assert len(heights) == 1, ('rows of different heights', heights)
    pg.evaluate("document.querySelectorAll('#disc .drow').forEach((r) => { r.same = true; })")
    s = until('the slow row does not come', lambda s: not s['waiting'] and not s['wheel'], 5)
    assert 'animation' in s['shown'] and steady(before) is True, s
    # the row in error is asked again alone, twice, and comes in its place
    retry = '.drow[data-key=comedy] [data-act=row-retry]'
    app.rule('with_genres=35', ms=500, status=500); app.settle(); pg.click(retry)
    until('no wheel in the row', lambda s: s['waiting'] == ['comedy']); until('no second message', lambda s: s['error'] == ['comedy'])
    app.rule('with_genres=35', ms=500); pg.click(retry)
    until('no wheel in the row', lambda s: s['waiting'] == ['comedy']); assert steady(before) is True
    until('the row does not come', lambda s: s['shown'] == films); assert steady(before) is True
    changed = pg.evaluate("[...document.querySelectorAll('#disc .drow')].filter((r) => !r.same).map((r) => r.dataset.key)")
    assert changed == ['animation', 'comedy'], ('other rows drawn again', changed)

    # another tab opened while the rows come: none of the first one is shown in it
    app.rule('with_genres=16', ms=1500); app.rule('with_genres=35')
    pg.click('[data-act=disc-mode][data-mode=popular]'); until('no first row', lambda s: s['shown'] and s['rows'][0] == 'action')
    pg.click('[data-act=disc-kind][data-kind=tv]')
    for _ in range(60):
        kinds = pg.evaluate("[...new Set([...document.querySelectorAll('#disc .poster[data-kind]')].map((c) => c.dataset.kind))]")
        assert kinds in ([], ['tv']), ('films among the series', kinds)
        time.sleep(.05)
    s = until('the series do not end', lambda s: not s['wheel'] and not s['waiting'])
    assert s['rows'] == 'action animation comedy scifi family drama crime mystery war western kids documentary reality talk news soap'.split() == s['shown'], s

    # the people, not read yet in this language: the directors wait for the films of one of them
    app.settings(language='de-DE'); app.rule('/person/10002', ms=2000)
    pg.click('[data-act=disc-kind][data-kind=person]'); pg.click('[data-act=disc-mode][data-mode=trending]')
    s = until('the slow row holds the others', lambda s: len(s['shown']) == 3)
    assert s == {'rows': ['acting', 'directing', 'music', 'writing'], 'shown': ['acting', 'music', 'writing'], 'waiting': ['directing'], 'error': [], 'wheel': True}, s
    pg.screenshot(path='e2e-shots/51-discover-slow-people.png')
    before = boxes(pg); s = until('the slow row does not come', lambda s: len(s['shown']) == 4 and not s['wheel']); assert steady(before) is True

    # no row at all: one message for the page, and all of them asked again
    app.rule('/discover/', status=503); app.rule('/trending/', status=503)
    app.settings(language='en-US')
    pg.goto(BASE + '#/library'); pg.goto(BASE + '#/discover'); pg.wait_for_selector('#disc .empty')
    assert 'HTTP 503' in pg.inner_text('#disc') and not pg.query_selector('#disc .drow, #disc .spinner')
    app.rule('/discover/'); app.rule('/trending/')
    pg.click('#disc [data-act=disc-retry]'); pg.wait_for_selector('#disc .drow [data-id], #disc .person-card')
    pg.close()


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
            assert not pg.query_selector('#disc .poster[data-wait] img, #disc .poster[data-wait] .noimg'), 'translated poster shown first'
            before = boxes(pg)
        out['first visit'] = times(pg)
        if not TIMES:
            assert out['first visit']['screen'] < out['first visit']['last'] < out['first visit']['posters'], out  # the order of the requests
            rest(pg)
            assert {k: boxes(pg)[k] for k in before} == before and pg.evaluate('window.shift') == 0, 'the page moved'
            # the original posters; the translated one when there is none, or on an error
            assert len(posters(pg)) == 190
            for id, src in posters(pg).items():
                assert src == ('fr-%s.jpg' if id[-1] == '9' or id == '1008' else 'ja-%s.jpg') % id, (id, src)
        n = app.settle()
        if not TIMES:
            # 38 lists and 360 posters, once each; the film in error may be asked by the page too. Then the
            # people: the credits of 20 titles, and 40 people
            assert 458 <= n <= 459, n
        out['switch to the series'] = series(pg)
        if not TIMES:
            assert out['switch to the series']['last'] < 300 and out['switch to the series']['waiting'] <= 1, out
            # a search that has not started yet is left with the page
            pg.fill('#lookup', 'Film')
            pg.click('[data-act=disc-kind][data-kind=movie]')
            time.sleep(.6)
            assert pg.query_selector('#disc .drow') and not pg.query_selector('#disc-grid'), 'search of the page left'
            app.asked()
            out['switch to the people'] = people(pg)
            # then the Popular rows, which the pages of the trades start with: ten pages of films, whose ten titles are the same
            assert out['switch to the people']['last'] < 300 and (n := app.settle()) == 20, (n, out)
        pg.close()
        app.settle()
        app.stop()

        # another launch
        app = App('-keep')
        app.asked()
        pg = visit(browser, errors)
        out['visit after a restart'] = times(pg)
        if not TIMES:
            rest(pg)
            got = posters(pg)
            assert len(got) == 190 and got['1000'] == 'ja-1000.jpg' and out['visit after a restart']['waiting'] <= 1, (got, out)
            assert out['visit after a restart']['last'] - out['visit after a restart']['first'] <= 20, ('the rows kept come one by one', out)
            out['people after a restart'] = people(pg)
        pg.close()
        out['requests after a restart'] = n = app.settle()
        if not TIMES:
            assert n <= 4, n  # nothing but the 2 posters in error
        app.stop()

        if not TIMES:
            slow_rows(browser)
    finally:
        app.stop()
    browser.close()
for k, v in out.items():
    print(f'{k}: {v}')
if not TIMES:
    errors = [e for e in errors if 'Failed to load resource' not in e]
    assert not errors, errors
    print('DISCOVER OK')
