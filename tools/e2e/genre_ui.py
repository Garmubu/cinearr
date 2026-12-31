"""The pages of the genres, with a TMDB of thousands of titles: the way there
and back, 2,000 titles scrolled, the three orders, a TMDB that fails or whose
order changes, a title added, a window resized.
Starts bin/e2e itself."""
import json, os, time, urllib.parse
from fractions import Fraction
from playwright.sync_api import sync_playwright
from app import App, BASE

shots = os.environ.get('E2E_SHOTS', 'e2e-shots/')
os.makedirs(shots, exist_ok=True)
POSTER = '<svg xmlns="http://www.w3.org/2000/svg" width="342" height="513"><rect width="342" height="513" fill="#345"/></svg>'
VIEW = "document.querySelector('#view')"
# the cards on the page, with the place of each in the list, and the names of the months
CARDS = """() => { const top = document.querySelector('#genre').getBoundingClientRect().top;
  return [...document.querySelectorAll('.genre-line .poster')].map((c) => { const r = c.getBoundingClientRect(); return [+c.dataset.id, Math.round(r.top - top), Math.round(r.left)]; }); }"""
MONTHS = """() => { const top = document.querySelector('#genre').getBoundingClientRect().top;
  return [...document.querySelectorAll('.genre-line .genre-month')].map((h) => [h.textContent, Math.round(h.getBoundingClientRect().top - top)]); }"""
TODAY = time.strftime('%Y-%m-%d')
errors, failed = [], []


def wait_for(what, test, timeout=15):
    for _ in range(int(timeout / .05)):
        if (x := test()):
            return x
        time.sleep(.05)
    raise AssertionError(what)


app = App('-genres')
try:
    app.settings(setupDone=True, uiLanguage='fr', language='fr-FR', searchOnAdd=False)

    def tmdb(genre, pages, kind='movie', full=False, **q):
        """The titles that TMDB gives to a search, page after page, each once: their ids, or all of them."""
        q = {'with_genres': genre, ('first_air_date' if kind == 'tv' else 'primary_release_date') + '.lte': TODAY, 'without_genres': '16,99', **q}
        out = {}
        for page in range(1, pages + 1):
            r = json.loads(app.tmdb(f'/discover/{kind}?' + urllib.parse.urlencode({**q, 'page': page})))
            for x in r['results']:
                if not x['adult']:
                    out.setdefault(x['id'], x)
            if page >= r['total_pages']:
                break
        return list(out.values() if full else out)

    def rated(genre, kind, mean, votes):
        """All the titles of a genre by weighted rating; mean in tenths."""
        weighted = lambda x: Fraction(round(x['vote_average'] * 10) * x['vote_count'] + mean * votes, x['vote_count'] + votes)
        return sorted(tmdb(genre, 500, kind, full=True, sort_by='vote_average.desc', **{'vote_count.gte': votes}), key=lambda x: (weighted(x), x['vote_count']), reverse=True)

    with sync_playwright() as p:
        browser = p.chromium.launch()
        pg = browser.new_page(viewport={'width': 1440, 'height': 900})
        pg.on('pageerror', lambda e: errors.append(str(e)))
        pg.on('console', lambda m: m.type == 'error' and 'Failed to load resource' not in m.text and errors.append(m.text))
        pg.on('requestfailed', lambda r: failed.append(r.url))
        pg.route('https://image.tmdb.org/**', lambda r: r.fulfill(body=POSTER, content_type='image/svg+xml'))
        cards = lambda: pg.evaluate(CARDS)
        items = lambda: pg.evaluate('genre.items.map((x) => [x.id, x.release_date])')
        top = lambda: pg.evaluate(VIEW + '.scrollTop')
        go = lambda y: pg.evaluate('(y) => new Promise((drawn) => { ' + VIEW + '.scrollTop = y; requestAnimationFrame(() => requestAnimationFrame(drawn)); })', y)
        def first(margin=0):
            """The first card on screen, below the head of the page."""
            above = pg.evaluate('aboveGenre()') + 70 + margin
            return next(c[0] for c in sorted(cards(), key=lambda c: (c[1], c[2])) if c[1] > above)
        quiet = lambda: wait_for('still loading', lambda: not pg.query_selector('#genre-more .spinner'))

        def order(name):
            pg.click(f'#genre-sort [data-sort={name}]'); pg.wait_for_selector('.genre-line .poster'); quiet()
            assert pg.locator('#genre-sort .active').count() == 1 and pg.get_attribute(f'[data-sort={name}]', 'aria-pressed') == 'true' and top() == 0

        # ---- every genre has its row, whose name is a link; there and back, at the same place
        pg.goto(BASE + '#/discover')
        pg.wait_for_selector('.drow[data-key=tvmovie]')
        rows = lambda: [r.get_attribute('data-key') for r in pg.query_selector_all('#disc .drow') if r.query_selector('h2 a') and len(r.query_selector_all('.poster')) == 10]
        films = 'action animation comedy fantasy horror thriller scifi drama romance crime mystery family war history western music documentary tvmovie'
        assert rows() == films.split(), rows()  # nothing trends in this TMDB: no top 10 of the week
        link = '.drow[data-key=western] h2 a'
        colour = lambda: pg.evaluate(f"getComputedStyle(document.querySelector('{link}')).color")
        pg.mouse.move(5, 5); plain = colour(); pg.hover(link); assert colour() != plain, 'nothing tells that the name is a link'
        pg.screenshot(path=shots + '40-genre-rows.png')
        pg.evaluate("document.querySelector('.drow[data-key=western] .drow-items').scrollLeft = 320"); time.sleep(.3)
        place = lambda: (top(), pg.evaluate("document.querySelector('.drow[data-key=western] .drow-items').scrollLeft"))
        before = place(); assert before[0] > 1000 and before[1] > 200, before
        pg.click(link); pg.wait_for_selector('.genre-line .poster')
        assert pg.evaluate('location.hash') == '#/genre/movie/western' and pg.inner_text('#nav .active').strip() == 'Découvrir'
        assert [pg.inner_text(x) for x in ('#genre-title', '.genre-head .tag', '#genre-sort .active')] == ['Western', 'Films', 'Popularité']
        pg.click('[data-act=go-back]'); pg.wait_for_selector('.drow[data-key=tvmovie]')
        assert place() == before, (place(), before)
        pg.click('#nav a[href="#/library"]'); pg.click('#nav a[href="#/discover"]'); pg.wait_for_selector('.drow[data-key=tvmovie]')
        assert top() == 0, 'the place is kept for the way back only'

        # ---- by popularity: 2,000 titles in the order of TMDB, once each, none of them moving
        app.tmdb('/_again?page=4')  # the order changes: the fourth page gives the titles of the first one
        pg.click('.drow[data-key=horror] h2 a'); pg.wait_for_selector('.genre-line .poster')
        pg.evaluate("() => { window.long = 0; new PerformanceObserver((l) => l.getEntries().forEach((e) => { window.long = Math.max(window.long, e.duration); })).observe({ type: 'longtask' }); }")
        seen, most = {}, 0
        while len(seen) < 2000:
            on = wait_for('no card on screen', cards)
            most = max(most, len(on))
            for id, y, x in on:
                assert seen.setdefault(id, (y, x)) == (y, x), f'{id} moved from {seen[id]} to {(y, x)}'
            assert len({(y, x) for _, y, x in on}) == len({c[0] for c in on}) == len(on), 'a title twice, or two titles at the same place'
            y = top(); go(y + 700); wait_for('the list does not go on', lambda: (go(y + 700), top() == y + 700)[1])
        got = [id for id, _ in sorted(seen.items(), key=lambda s: s[1])]
        assert got == tmdb(27, 110)[:len(got)], 'not the order of TMDB'
        assert most < 100, f'{most} cards on the page'
        pg.screenshot(path=shots + '41-genre-popularity.png')
        print(f'{len(got)} titles scrolled: {most} cards on the page at most, longest task {pg.evaluate("window.long"):.0f} ms')
        app.tmdb('/_again?page=0')
        # their posters are those of their own language, on the cards that left the page and came back too
        go(0); wait_for('posters still waiting', lambda: not pg.query_selector('.genre-line [data-wait]'))
        for id, src in pg.evaluate("[...document.querySelectorAll('.genre-line .poster')].map((c) => [+c.dataset.id, c.querySelector('img').src.split('/').pop()])"):
            assert src == f'{"ja" if id % 2 else "en"}-{id}.jpg', (id, src)

        # ---- by rating: the best first by weighted rating, among those with enough votes; each card has that of TMDB
        order('rating')
        best = rated(27, 'movie', 66, 1000)
        places = {}
        while len(places) < len(best):  # to the end
            for id, y, x in wait_for('no card on screen', cards):
                assert places.setdefault(id, (y, x)) == (y, x), f'{id} moved'
            y = top(); go(y + 700)
            if top() == y:
                quiet(); time.sleep(.1)
        got = [i for i, _ in items()]
        assert got == [x['id'] for x in best] == [id for id, _ in sorted(places.items(), key=lambda p: p[1])] and len(got) > 300, (len(got), got[:20])
        go(0); notes = [float(x.split('★')[1]) for x in pg.locator('.genre-line .poster .y').all_inner_texts()]
        assert len(notes) == len(cards()) and notes == [x['vote_average'] for x in best[:len(notes)]] != sorted(notes, reverse=True), notes
        pg.screenshot(path=shots + '42-genre-rating.png')

        # ---- by date: the months from the last one, their twenty titles with the most votes, nothing to come
        order('date')
        for _ in range(12):
            y = top(); go(y + 800); wait_for('the list does not go on', lambda: (go(y + 800), top() == y + 800)[1]); quiet()
            months = pg.evaluate(MONTHS)
            for id, place, _ in cards():  # each card is under the name of its month
                name = max((m for m in months if m[1] < place), key=lambda m: m[1], default=None)
                date = dict(items())[id]
                assert not name or name[0] == pg.evaluate("(m) => genreLine({ month: m }).textContent", date[:7]), (name, date)
        dates = [d for _, d in items()]
        assert dates == sorted(dates, reverse=True) and dates[0] <= TODAY, dates[:5]
        per_month = {m: sum(d[:7] == m for d in dates) for m in {d[:7] for d in dates}}
        assert len(per_month) > 5 and max(per_month.values()) == 20, per_month
        names = {}
        for lang in ('en', 'fr', 'es', 'it', 'de', 'pt', 'pt-br', 'fr'):
            names[lang] = pg.evaluate("(l) => setLanguage(l).then(() => genreLine({ month: '2026-12' }).textContent)", lang)
        assert names == {'en': 'December 2026', 'fr': 'Décembre 2026', 'es': 'Diciembre de 2026', 'it': 'Dicembre 2026', 'de': 'Dezember 2026', 'pt': 'Dezembro de 2026', 'pt-br': 'Dezembro de 2026'}, names
        pg.screenshot(path=shots + '43-genre-date.png')
        # TMDB fails: a message, and the list goes on from where it was
        count = len(items())
        app.tmdb('/_down?on=1')
        go(10 ** 7); pg.wait_for_selector('#genre-more [data-act=genre-retry]')
        assert 'HTTP 503' in pg.inner_text('#genre-more') and len(items()) == count and cards()
        pg.screenshot(path=shots + '44-genre-error.png')
        pg.click('[data-act=genre-retry]'); wait_for('no second message', lambda: pg.query_selector('#genre-more [data-act=genre-retry]'))
        app.tmdb('/_down?on=0')
        pg.click('[data-act=genre-retry]'); wait_for('nothing more', lambda: len(items()) > count); quiet()
        now = [d for _, d in items()]
        assert now[:count] == dates and now == sorted(now, reverse=True) and len({i for i, _ in items()}) == len(now)
        assert not pg.query_selector('[data-act=genre-retry]')

        # ---- another order: what was asked for the first one is given up
        pg.goto(BASE + '#/genre/movie/thriller'); pg.wait_for_selector('.genre-line .poster'); quiet()
        app.tmdb('/_slow?ms=1500'); failed.clear()
        pg.click('[data-sort=rating]'); pg.wait_for_timeout(300); pg.click('[data-sort=date]'); pg.wait_for_timeout(300)
        assert any('sort=rating' in u for u in failed) and pg.inner_text('#genre-sort .active') == 'Date de sortie', failed
        app.tmdb('/_slow?ms=0'); pg.wait_for_selector('.genre-line .genre-month', timeout=20000); quiet()
        assert [d for _, d in items()] == sorted([d for _, d in items()], reverse=True)

        # ---- a title added from the page stays marked when its card leaves the page and comes back,
        # and its own page leads back to the same place
        go(400); time.sleep(.2)
        id = first(); card = f'.genre-line .poster[data-id="{id}"]'
        pg.hover(card); pg.click(card + ' .add'); pg.wait_for_selector(card + ' .badge.lib')
        assert pg.evaluate('location.hash') == '#/genre/movie/thriller'
        go(9000); wait_for('the card stays on the page', lambda: (go(9000), not pg.query_selector(card))[1])
        go(400); pg.wait_for_selector(card + ' .badge.lib')
        pg.click(card + ' .img'); pg.wait_for_selector('.hero h1'); assert pg.evaluate('location.hash') == f'#/movie/{id}'
        pg.go_back(); pg.wait_for_selector(card + ' .badge.lib')
        assert top() == 400 and pg.inner_text('#genre-sort .active') == 'Date de sortie' and pg.inner_text('#genre-title') == 'Thriller'
        # the preview of another one, closed: nothing moves
        other = first(100); assert other != id
        pg.click(f'.genre-line .poster[data-id="{other}"] .img'); pg.wait_for_selector('.preview-poster'); pg.keyboard.press('Escape')
        assert top() == 400 and not pg.query_selector('.modal')

        # ---- a window resized keeps the first title on screen, with other columns
        go(5000); time.sleep(.3)
        id, columns = first(), len({c[2] for c in cards()})
        for width in (1000, 2400, 600, 1440):
            pg.set_viewport_size({'width': width, 'height': 900}); time.sleep(.4)
            line = next(c for c in cards() if c[0] == id)
            above = pg.evaluate('aboveGenre()')
            assert -400 < line[1] - above < 700, (width, line, above)
            assert (len({c[2] for c in cards()}) == columns) == (width == 1440), width
            if width == 600:
                pg.screenshot(path=shots + '45-genre-600.png')

        # ---- a series; the page opened by its address; an address that leads to nothing; TMDB down at once
        pg.goto(BASE + '#/discover'); pg.click('[data-act=disc-kind][data-kind=tv]'); pg.wait_for_selector('.drow[data-key=soap]')
        assert rows() == 'action animation comedy scifi family drama crime mystery war western kids documentary reality talk news soap'.split(), rows()
        assert [h.strip() for h in pg.locator('.drow h2').all_inner_texts()][9:] == ['Western', 'Enfants', 'Documentary', 'Téléréalité', 'Talk-show', 'Actualités', 'Feuilleton']  # in French where TMDB is not
        pg.focus('.drow[data-key=kids] h2 a'); pg.keyboard.press('Enter'); pg.wait_for_selector('.genre-line .poster[data-kind=tv]')
        assert pg.inner_text('#genre-title') == 'Enfants' and pg.inner_text('.genre-head .tag') == 'Séries'
        order('rating')
        got = [i for i, _ in items()]
        assert got == [x['id'] for x in rated(10762, 'tv', 77, 200)][:len(got)]
        pg.reload(); pg.wait_for_selector('.genre-line .poster[data-kind=tv]'); assert pg.inner_text('#genre-title') == 'Enfants'
        pg.click('[data-act=go-back]'); pg.wait_for_selector('.drow[data-key=soap]')
        pg.goto(BASE + '#/genre/movie/nothing'); pg.wait_for_selector('#genre-more .empty'); assert 'Genre inconnu' in pg.inner_text('#genre-more')
        app.tmdb('/_down?on=1')
        pg.goto(BASE + '#/genre/movie/war'); pg.wait_for_selector('#genre-more .empty'); assert 'HTTP 503' in pg.inner_text('#genre-more')
        app.tmdb('/_down?on=0')
        pg.click('[data-act=genre-retry]'); pg.wait_for_selector('.genre-line .poster'); assert not pg.query_selector('#genre-more .empty')
        # a genre with few titles: its first months without waiting for the empty ones, and an end
        app.settings(uiLanguage='fr'); quiet(); json.loads(app.tmdb('/_asked'))
        pg.goto(BASE + '#/genre/movie/western'); pg.wait_for_selector('.genre-line .poster'); quiet(); app.tmdb('/_asked')
        order('date')
        assert (n := sum(u.startswith('/discover') for u in json.loads(app.tmdb('/_asked')))) < 15, n
        last = -1
        while last != (last := len(items())):
            go(10 ** 7); time.sleep(.4); quiet()
        assert not pg.query_selector('#genre-more *') and items()[-1][1] < '1945', items()[-1]
        browser.close()
finally:
    app.stop()
assert not errors, errors
print('GENRES OK')
