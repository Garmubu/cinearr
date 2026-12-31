"""The pages of the trades (actors, directors, composers, writers), with a TMDB of
thousands of films that takes 120 ms to answer: the way there and back, 500 people
scrolled in each, a TMDB that fails, another launch. Starts bin/e2e itself."""
import json, os, time
from playwright.sync_api import sync_playwright
from app import App, BASE

shots = os.environ.get('E2E_SHOTS', 'e2e-shots/')
os.makedirs(shots, exist_ok=True)
PHOTO = '<svg xmlns="http://www.w3.org/2000/svg" width="342" height="513"><rect width="342" height="513" fill="#456"/></svg>'
VIEW = "document.querySelector('#view')"
CARDS = """() => { const top = document.querySelector('#genre').getBoundingClientRect().top;
  return [...document.querySelectorAll('.genre-line .person-card')].map((c) => { const r = c.getBoundingClientRect(); return [+c.hash.split('/').pop(), Math.round(r.top - top), Math.round(r.left), Math.round(r.height)]; }); }"""
TRADES = {'acting': ('Acteurs et actrices', 1), 'directing': ('Réalisateurs et réalisatrices', 2), 'music': ('Compositeurs et compositrices', 3), 'writing': ('Scénaristes', 4)}
errors = []


def wait_for(what, test, timeout=30):
    for _ in range(int(timeout / .02)):
        if (x := test()):
            return x
        time.sleep(.02)
    raise AssertionError(what)


def visit(browser):
    pg = browser.new_page(viewport={'width': 1440, 'height': 900})
    pg.on('pageerror', lambda e: errors.append(str(e)))
    pg.on('console', lambda m: m.type == 'error' and 'Failed to load resource' not in m.text and errors.append(m.text))
    pg.route('https://image.tmdb.org/**', lambda r: r.fulfill(body=PHOTO, content_type='image/svg+xml'))
    pg.goto(BASE + '#/discover')
    return pg


app = App('-genres')
try:
    app.settings(setupDone=True, uiLanguage='fr', language='fr-FR')
    app.tmdb('/_week?on=1'); app.tmdb('/_slow?ms=120')
    asked = lambda: [u for u in json.loads(app.tmdb('/_asked')) if u.startswith('/movie/') and '/images' not in u]
    with sync_playwright() as p:
        browser = p.chromium.launch()
        pg = visit(browser)
        top = lambda: pg.evaluate(VIEW + '.scrollTop')
        go = lambda y: pg.evaluate('(y) => new Promise((drawn) => { ' + VIEW + '.scrollTop = y; requestAnimationFrame(() => requestAnimationFrame(drawn)); })', y)
        cards = lambda: pg.evaluate(CARDS)
        ids = lambda: pg.evaluate('genre.items.map((x) => x.id)')
        rows = lambda: {r.get_attribute('data-key'): [int(a.get_attribute('href').split('/')[-1]) for a in r.query_selector_all('.person-card')] for r in pg.query_selector_all('#disc .drow')}

        def people(mode):
            pg.click('[data-act=disc-kind][data-kind=person]'); pg.click(f'[data-act=disc-mode][data-mode={mode}]')
            wait_for('no row', lambda: len(rows()) == 4 and not pg.query_selector('#disc-rest'))
            names = [h.strip() for h in pg.locator('#disc .drow h2').all_inner_texts()]
            assert names == [t for t, _ in TRADES.values()], names
            return rows()

        def scroll(trade, n):
            """Scrolls until n people were on screen; the longest waits at the end of the list, in ms."""
            seen, most, waits = {}, 0, []
            while len(seen) < n:
                on = cards(); most = max(most, len(on))
                for id, y, x, height in on:
                    assert seen.setdefault(id, (y, x)) == (y, x), f'{id} moved'
                assert len({(y, x) for _, y, x, _ in on}) == len({c[0] for c in on}) == len(on), 'someone twice, or two people at the same place'
                y, start = top(), time.time()
                wait_for('the list does not go on', lambda: (go(y + 450), top() == y + 450)[1])
                waits.append(round(1000 * (time.time() - start)))
            assert most < 100, f'{most} cards on the page'
            got = ids()
            assert len(set(got)) == len(got) and [i for i, _ in sorted(seen.items(), key=lambda s: s[1])] == got[:len(seen)]
            # an actor may have directed two films; nobody else comes from another trade
            assert {i // 1000000 for i in got} <= {TRADES[trade][1], 1}, {i // 1000000 for i in got}
            return sorted(waits, reverse=True)

        # ---- from Trending: the page of a trade starts with its Popular row
        week = people('trending')
        assert all(len(r) == 10 for r in week.values()), week
        go(10 ** 6); pg.evaluate("document.querySelector('.drow[data-key=music] .drow-items').scrollLeft = 300"); time.sleep(.3)
        place = lambda: (top(), pg.evaluate("document.querySelector('.drow[data-key=music] .drow-items').scrollLeft"))
        before = place(); assert before[0] > 200 and before[1] > 200, before
        pg.screenshot(path=shots + '60-people-rows.png')
        start = time.time()
        pg.click('.drow[data-key=music] h2 a'); pg.wait_for_selector('.genre-line .person-card')
        print(f'first visit: first composers in {1000 * (time.time() - start):.0f} ms', end=', ')
        assert pg.evaluate('location.hash') == '#/genre/person/music' and pg.inner_text('#genre-title') == TRADES['music'][0] and pg.inner_text('#nav .active').strip() == 'Découvrir'
        assert not pg.query_selector('#genre-sort, .genre-head .tag, .genre-head .chip'), 'an order to choose'
        wait_for('a single part', lambda: len(ids()) > 40)
        print(f'three screens in {1000 * (time.time() - start):.0f} ms')
        first = ids()
        card = pg.query_selector('.genre-line .person-card').inner_text().split('\n')
        assert card[0].startswith('Person 3') and 'Title ' in card[-1] and 'Musique' not in card, card
        pg.screenshot(path=shots + '61-trade.png')

        # ---- the page of a person, and back to the same place
        go(500); time.sleep(.2); id = next(c[0] for c in cards() if 600 < c[1] < 900); pg.click(f'.genre-line .person-card[href="#/person/{id}"]')
        pg.wait_for_selector('.person-head'); assert pg.evaluate('location.hash') == f'#/person/{id}'
        pg.click('[data-act=go-back]'); pg.wait_for_selector(f'.genre-line .person-card[href="#/person/{id}"]')
        assert top() == 500 and ids()[:len(first)] == first, top()
        pg.click('[data-act=go-back]'); wait_for('no row', lambda: rows() == week)
        wait_for(f'not the same place: {before}, {place()}', lambda: place() == before, 3)
        assert pg.get_attribute('[data-act=disc-kind][data-kind=person]', 'aria-selected') == 'true'

        # ---- 500 people of each trade, from Popular
        row = people('popular')
        assert row['music'] == first[:10] and all(len(r) == 10 for r in row.values()), (row['music'], first[:10])
        for trade in ['music', 'directing', 'writing', 'acting']:
            pg.click(f'.drow[data-key={trade}] h2 a'); pg.wait_for_selector('.genre-line .person-card')
            go(0); waits = scroll(trade, 500)
            assert ids()[:10] == row[trade], (trade, ids()[:10], row[trade])
            print(f'{trade}: 500 people scrolled, longest waits {waits[:5]} ms, {sum(w > 100 for w in waits)} over 100 ms out of {len(waits)}')
            if trade == 'writing':
                # TMDB fails: a message, what is shown stays, and the list goes on from there
                count = len(ids()); app.tmdb('/_down?on=1')
                for _ in range(200):
                    go(10 ** 7)
                    if pg.query_selector('#genre-more [data-act=genre-retry]'):
                        break
                    time.sleep(.05)
                assert 'HTTP 503' in pg.inner_text('#genre-more') and len(ids()) >= count and cards(), pg.inner_text('#genre-more')
                count = ids(); app.tmdb('/_down?on=0')
                pg.click('[data-act=genre-retry]'); wait_for('nothing more', lambda: len(ids()) > len(count))
                assert ids()[:len(count)] == count and len(set(ids())) == len(ids())
            pg.click('[data-act=go-back]'); wait_for('no row', lambda: rows() == row)
        lists = {t: app.api('GET', f'/discover/genre?kind=person&genre={t}')['results'] for t in TRADES}
        pace = json.loads(app.tmdb('/_pace'))
        # 40 a second as they leave Cinearr; the first ones of a second and the last ones of another may come together
        assert pace['tenSeconds'] <= 440 and pace['together'] <= 20, pace
        # those of the week are read again each day, apart
        of_week = {x['id'] for page in (1, 2) for x in json.loads(app.tmdb(f'/trending/movie/week?page={page}'))['results']}
        credits = [u.split('?')[0] for u in asked()]; twice = {u for u in credits if credits.count(u) > 1}
        assert all(int(u.split('/')[-1]) in of_week for u in twice), ('credits asked twice', twice)
        print(f'{len(credits)} credits, {pace["tenSeconds"]} requests in ten seconds at most, {pace["together"]} at the same time')
        # an address that names nothing
        pg.goto(BASE + '#/genre/person/nothing'); pg.wait_for_selector('#genre-more [data-act=genre-retry]')
        pg.close(); time.sleep(3)
        app.stop()

        # ---- another launch: the same people, without asking for their films again
        app = App('-genres', '-keep')
        app.settings()  # the language of the messages, which the harness does not read at its start
        app.tmdb('/_week?on=1'); app.tmdb('/_slow?ms=120')
        pg = visit(browser); people('popular'); asked()
        start = time.time()
        pg.click('.drow[data-key=directing] h2 a'); pg.wait_for_selector('.genre-line .person-card')
        shown = 1000 * (time.time() - start)
        wait_for('a single part', lambda: len(ids()) > 40)
        print(f'another launch: first directors in {shown:.0f} ms, three screens in {1000 * (time.time() - start):.0f} ms', end=', ')
        waits = scroll('directing', 400)
        print(f'longest waits {waits[:5]} ms')
        assert ids()[:len(lists['directing'])] == [x['id'] for x in lists['directing']]
        n = len(asked()); assert n < 60, f'{n} credits asked again'
        browser.close()
    assert not errors, errors
    print('PEOPLE OK')
finally:
    app.stop()
