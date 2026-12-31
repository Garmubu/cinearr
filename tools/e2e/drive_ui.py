# Drives the interface of tools/e2e with Playwright (pip install playwright).
# Run it through tools/e2e/run.sh, or start the harness first:
#   PATH=$PWD/tools/e2e/fakebin:$PATH go run ./tools/e2e > /tmp/e2e.log
# (tools/e2e/fakebin/vlc is a fake player that records its arguments).
import json, os, re, shutil, sys, time, urllib.request
from playwright.sync_api import sync_playwright

info = json.loads(open('/tmp/e2e.log').readline().split(' ', 1)[1])
BASE = 'http://127.0.0.1:7980/'
ARGS = os.environ.get('CINEARR_PLAYER_LOG', '/tmp/cinearr-player-args.txt')  # what the player received
shots = os.environ.get('E2E_SHOTS', 'e2e-shots/')
os.makedirs(shots, exist_ok=True)
errors = []

def wait_text(pg, sel, text, timeout=10):
    for _ in range(int(timeout / 0.1)):
        if text in pg.inner_text(sel):
            return
        time.sleep(0.1)
    raise AssertionError(f'{text!r} not in {sel}: {pg.inner_text(sel)[:200]!r}')

with sync_playwright() as p:
    b = p.chromium.launch()
    pg = b.new_page(viewport={'width': 1440, 'height': 900})
    pg.on('console', lambda m: errors.append(m.text) if m.type == 'error' else None)
    pg.on('pageerror', lambda e: errors.append(str(e)))
    pg.goto(BASE)
    pg.wait_for_selector('.setup')
    wait_text(pg, '.setup', 'Welcome to Cinearr')  # English by default
    pg.screenshot(path=shots + '01-setup-welcome-en.png')
    pg.click('[data-act=pick-lang][data-lang=fr]')
    wait_text(pg, '.setup', 'Bienvenue dans Cinearr')
    # the motto stays in French in every language
    assert 'Pour que la culture soit accessible au plus grand nombre' in pg.inner_text('.setup .motto')
    assert pg.evaluate("getComputedStyle(document.querySelector('.setup .motto')).fontStyle") == 'italic'
    pg.screenshot(path=shots + '01-setup-welcome-fr.png')
    # the built-in TMDB key: no TMDB step, the torrent client comes next
    pg.click('[data-act=w-next]')
    pg.wait_for_selector('[data-act=dc-kind]')
    assert not pg.query_selector('#f-tmdbKey')
    wait_text(pg, '.setup', 'Étape 2 / 6')
    pg.click('[data-act=dc-kind][data-kind=transmission]')
    assert pg.input_value('#dc-url') == 'http://127.0.0.1:9091', pg.input_value('#dc-url')
    pg.fill('#dc-url', info['transmission']); pg.fill('#dc-user', 'admin'); pg.fill('#dc-pass', 'secret')
    pg.click('[data-act=test-client]'); pg.wait_for_selector('#dc-res .ok-text')
    pg.screenshot(path=shots + '03-setup-client.png')
    pg.click('[data-act=w-next]')
    pg.fill('#f-libraryPath', info['library'])
    pg.fill('#f-seriesPath', info['series'])
    pg.click('[data-act=w-next]')
    pg.wait_for_selector('.pcard')
    lang = pg.evaluate("fetch('/api/settings').then(r => r.json()).then(s => s.language)")
    assert lang == 'fr-FR', lang  # the film pages follow the language chosen first
    pg.click('.pcard[data-id=vlc]'); pg.wait_for_selector('#player-res .ok-text')
    pg.screenshot(path=shots + '04-setup-player.png')
    pg.click('[data-act=w-next]')
    # indexers step: add the demo tracker
    pg.click('.setup [data-act=add-indexer]')
    pg.wait_for_selector('#def-list .def')
    assert pg.locator('[data-act=pick-torznab]').count() == 1
    pg.fill('#def-q', 'demo')
    pg.screenshot(path=shots + '05-indexer-list.png')
    pg.wait_for_timeout(500); pg.click('#def-list [data-act=pick-def]')
    pg.wait_for_selector('[data-test]')
    pg.click('[data-test]'); pg.wait_for_selector('#cfg-result .ok-text', timeout=30000)
    pg.screenshot(path=shots + '06-indexer-config.png')
    pg.click('[data-save]')
    pg.wait_for_selector('#idx .item')
    pg.click('[data-act=w-next]')
    # subtitles step: choose a provider without account
    pg.fill('#f-subtitles-languages', 'fr, en')
    pg.click('[data-act=sub-add]')
    pg.wait_for_selector('[data-pick-sub=yifysubtitles]')
    pg.screenshot(path=shots + '07-subtitle-catalog.png')
    pg.click('[data-pick-sub=yifysubtitles]')
    pg.wait_for_selector('#sub-providers .item')
    pg.screenshot(path=shots + '08-setup-subtitles.png')
    pg.click('[data-act=w-next]')
    pg.wait_for_selector('#disc .poster')
    all_rows = lambda: pg.wait_for_selector('#disc-rest', state='detached')  # they come one by one
    all_rows(); time.sleep(0.5)
    assert 'Doomsday' not in pg.inner_text('#disc'), 'unreleased film listed'
    assert pg.locator('[data-act=quit]').count() == 0, 'Quit button still shown'
    pg.screenshot(path=shots + '09-discover.png')
    # top 10 rows: the week, then one search per genre (a title can be in several rows)
    def rows_of(tab):
        all_rows()
        return pg.evaluate("""() => [...document.querySelectorAll('#disc .drow:not(:has(.drow-held))')].map((r) => ({
            title: r.querySelector('h2').textContent,
            ids: [...r.querySelectorAll('.poster')].map((p) => p.dataset.id),
            ranks: [...r.querySelectorAll('.rank')].map((x) => x.textContent) }))""")
    rows = rows_of('trending')
    # empty genres (fantasy, horror) are left out, unless a row below came before them; the fake TMDB names genres in English
    assert [r['title'] for r in rows] == ['Top 10 des tendances', 'Action & Aventure', 'Animation', 'Comedy', 'Thriller', 'Science Fiction', 'Drama', 'Policier'], [r['title'] for r in rows]
    assert rows[0]['ranks'][:3] == ['1', '2', '3'], rows[0]
    by_title = {r['title']: r['ids'] for r in rows}
    assert '496243' in by_title['Comedy'] and '496243' in by_title['Thriller'], rows  # Parasite: comedy and thriller
    assert '129' in by_title['Animation'] and all('129' not in r['ids'] for r in rows[1:] if r['title'] != 'Animation'), rows
    pg.click('[data-act=disc-mode][data-mode=popular]'); pg.wait_for_selector('#disc .drow'); time.sleep(.3)
    assert len(rows_of('popular')) == 7
    pg.click('[data-act=disc-mode][data-mode=trending]'); pg.wait_for_selector('#disc .drow'); time.sleep(.3)
    pg.click('#disc .poster[data-id="27205"]')
    pg.wait_for_selector('.preview-poster')
    time.sleep(0.4)
    box = pg.locator('.preview-poster').bounding_box()
    assert abs(box['height'] / box['width'] - 1.5) < 0.05, box
    pg.screenshot(path=shots + '10-preview.png')
    pg.click('[data-addnow]')
    # the user stays on Discover to add other titles; the poster says it is added
    pg.wait_for_selector('#disc .poster[data-id="27205"] .badge.lib')
    pg.wait_for_selector('.modal', state='detached')
    assert pg.evaluate('location.hash') == '#/discover', pg.evaluate('location.hash')
    pg.click('#disc .poster[data-id="27205"]')
    pg.wait_for_selector('.hero h1')
    time.sleep(1)
    # adding does not download anything by itself
    assert pg.locator('.hero .badge.wanted').count() == 1, pg.inner_text('.hero')
    pg.screenshot(path=shots + '11-movie-added.png')
    pg.click('.hero [data-act=autosearch]')
    pg.wait_for_selector('.hero .badge.downloading, .hero .badge.wanted:has-text("%"), .hero .badge.importing, .hero .badge.available', timeout=60000)
    pg.goto(BASE + '#/downloads'); time.sleep(1.5)
    if pg.locator('#dl [data-act=cancel]').count():
        pg.click('#dl [data-act=cancel]')
        pg.wait_for_selector('#cancel-block')
        assert not pg.is_checked('#cancel-block')
        pg.screenshot(path=shots + '12-cancel-dialog.png')
        pg.click('.modal [data-no]')
    pg.goto(BASE + '#/movie/27205')
    pg.wait_for_selector('.hero .badge.available', timeout=90000)
    time.sleep(1)
    pg.screenshot(path=shots + '13-movie-available.png')
    pg.click('.hero [data-act=manual]')
    pg.wait_for_selector('.modal table', timeout=60000)
    assert 'Shutter' not in pg.inner_text('.modal'), 'release of another film shown'
    assert pg.locator('.modal button:has-text("Télécharger")').count() > 0, 'download button label'
    # the results come as the indexers answer; the switch of the private
    # indexers only shows with a private indexer
    pg.wait_for_selector('.modal [data-done="1"]', state='attached', timeout=60000)
    assert not pg.query_selector('.modal .dt-pending'), 'indexers still searching after the end'
    assert not pg.query_selector('.modal [data-act=search-private]'), 'private switch without private indexer'
    # HDR: a tag next to the quality of the only release that announces it
    tags = "[...document.querySelectorAll('.modal .tag.h')].map((x) => [x.closest('tr').querySelector('.rel-title').textContent, x.previousElementSibling.textContent, x.textContent, x.title])"
    assert pg.evaluate(tags) == [['Inception.2010.2160p.UHD.BluRay.REMUX.HDR.HEVC.Atmos-FGT', 'Remux-2160p', 'HDR', 'Image HDR : demande un écran HDR']], pg.evaluate(tags)
    assert 'Les couleurs peuvent être fausses' in pg.evaluate("hdrTags(['Dolby Vision'])") and 'Les couleurs' not in pg.evaluate("hdrTags(['Dolby Vision', 'HDR10'])")
    pg.screenshot(path=shots + '14-manual-search.png')
    pg.keyboard.press('Escape')
    pg.click('[data-act=play]'); time.sleep(1)
    # what is not a video is not opened: it stays in the library
    film = pg.evaluate("fetch('/api/movies').then(r => r.json()).then(l => l.find(m => m.tmdbId === 27205).file.path)")
    os.remove(ARGS)
    seen = len(errors)
    with open(film, 'r+b') as f:
        start = f.read(64); f.seek(0); f.write(b'<!DOCTYPE html>'.ljust(64))
    pg.click('[data-act=play]'); wait_text(pg, '#toasts', 'Ce fichier n’est pas une vidéo.')
    pg.screenshot(path=shots + '14b-not-a-video.png')
    assert not os.path.exists(ARGS), 'the player was opened'
    del errors[seen:]  # the answer of the API
    with open(film, 'r+b') as f:
        f.write(start)
    pg.click('[data-act=play]'); time.sleep(1)
    assert os.path.exists(ARGS), 'the player was not opened'
    pg.goto(BASE + '#/settings'); pg.wait_for_selector('.tabs'); time.sleep(.5)
    pg.screenshot(path=shots + '15-settings-general.png')
    for tab in ['client', 'quality', 'subtitles', 'player']:
        pg.click(f'[data-act=set-tab][data-tab={tab}]'); time.sleep(.6)
        pg.screenshot(path=shots + f'16-settings-{tab}.png')
    # switching tabs keeps unsaved values
    pg.click('[data-act=set-tab][data-tab=general]')
    pg.fill('#f-tmdbKey', 'changed-key')
    pg.click('[data-act=set-tab][data-tab=library]')
    pg.click('[data-act=set-tab][data-tab=general]')
    assert pg.input_value('#f-tmdbKey') == 'changed-key'
    # leaving with changes not saved: the page stays, the box shakes at each try
    pg.click('#nav a[href="#/discover"]'); pg.wait_for_selector('#unsaved')
    assert pg.evaluate('location.hash').startswith('#/settings'), pg.evaluate('location.hash')
    pg.screenshot(path=shots + '16b-settings-unsaved.png')
    pg.click('#nav a[href="#/library"]'); time.sleep(.1)
    assert 'shake' in pg.get_attribute('#unsaved', 'class')
    pg.click('#unsaved [data-unsaved=discard]')
    pg.wait_for_selector('#lib')  # it goes where the user wanted to go
    assert not pg.query_selector('#unsaved')
    pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#f-tmdbKey')
    assert pg.input_value('#f-tmdbKey') != 'changed-key'
    # "Save" in the box saves, then leaves
    pg.fill('#f-tmdbKey', 'demo-key')
    pg.click('#nav a[href="#/discover"]'); pg.wait_for_selector('#unsaved')
    pg.click('#unsaved [data-unsaved=save]')
    pg.wait_for_selector('#disc')
    assert pg.evaluate("fetch('/api/settings').then(r => r.json()).then(s => s.tmdbKey)") == 'demo-key'
    # without changes, every tab visited, leaving is free
    pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#f-tmdbKey')
    for tab in ['client', 'library', 'recycle', 'lists', 'quality', 'subtitles', 'player', 'data', 'general']:
        pg.click(f'[data-act=set-tab][data-tab={tab}]'); time.sleep(.3)
    pg.click('#nav a[href="#/discover"]'); pg.wait_for_selector('#disc')
    assert not pg.query_selector('#unsaved'), 'settings seen as changed without any change'
    pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#f-tmdbKey')
    pg.fill('#f-tmdbKey', 'demo-key')
    # change the interface language from the settings
    pg.select_option('#f-uiLanguage', 'de')
    pg.click('.page-head [data-act=save-settings]')
    wait_text(pg, '.tabs', 'Allgemein')
    pg.screenshot(path=shots + '17-settings-de.png')
    pg.select_option('#f-uiLanguage', 'fr')
    pg.click('.page-head [data-act=save-settings]')
    wait_text(pg, '.tabs', 'Général')
    # titles marked as adult, which the fake TMDB always gives: only with the setting
    def adult_titles(show):
        def look(what):
            all_rows(); time.sleep(.3)
            text = pg.inner_text('#disc')
            assert ('marqué' in text) == show, (what, show, text)
        pg.goto(BASE + '#/discover'); pg.wait_for_selector('#disc .drow')
        for kind, title in [('tv', 'Game of Thrones'), ('movie', 'Matrix')]:
            pg.click('[data-act=disc-kind][data-kind=%s]' % kind); pg.wait_for_selector('#disc .poster[data-kind=%s]' % kind); look('trending ' + kind)
            pg.click('[data-act=disc-mode][data-mode=popular]'); pg.wait_for_selector('#disc .drow'); look('popular ' + kind)
            pg.click('[data-act=disc-mode][data-mode=trending]'); pg.wait_for_selector('#disc .drow')
            pg.fill('#lookup', 'marqu'); pg.wait_for_selector('#disc .drow', state='detached')
            wait_text(pg, '#disc', 'marqué' if show else 'Aucun'); look('search ' + kind)
            # nothing to show on the first page of results: the next one comes all the same
            pg.fill('#lookup', 'two pages')
            wait_text(pg, '#disc', title); look('two pages ' + kind)
            pg.fill('#lookup', ''); pg.wait_for_selector('#disc .drow')
        # the people too, and their titles
        pg.click('[data-act=disc-kind][data-kind=person]'); pg.wait_for_selector('#disc .drow'); look('people')
        assert ('Marked Director' in pg.inner_text('#disc')) == show, pg.inner_text('#disc')
        pg.fill('#lookup', 'kurosawa'); pg.wait_for_selector('#disc .drow', state='detached'); pg.wait_for_selector('.person-card')
        assert ('Marked Kurosawa' in pg.inner_text('#disc')) == show, pg.inner_text('#disc')
        pg.goto(BASE + '#/person/5602'); pg.wait_for_selector('.person-head')
        assert ('marqué' in pg.inner_text('#person')) == show, pg.inner_text('#person')
        seen = len(errors)
        pg.goto(BASE + '#/person/99'); pg.wait_for_selector('.person-head' if show else '#person [data-act=person-retry]')
        del errors[seen:]  # the answer of the API
        pg.click('[data-act=disc-kind][data-kind=movie]'); pg.wait_for_selector('#disc .drow')
    adult_titles(False)
    for show in [True, False]:
        pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#f-includeAdult')
        assert pg.is_checked('#f-includeAdult') != show
        pg.click('#f-includeAdult')
        if show:
            pg.locator('#f-includeAdult').scroll_into_view_if_needed(); pg.screenshot(path=shots + '15b-settings-adult.png')
        pg.click('.page-head [data-act=save-settings]'); time.sleep(.5)
        adult_titles(show)
    pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#f-proxy-type')
    # proxy (VPN): the address typed with its port is split on save
    pg.click('[data-act=set-tab][data-tab=general]')
    pg.select_option('#f-proxy-type', 'socks5')
    pg.fill('#f-proxy-host', 'socks5://nl.socks.example.com:1080')
    pg.click('.page-head [data-act=save-settings]'); time.sleep(.8)
    pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#f-proxy-host'); time.sleep(.3)
    assert pg.input_value('#f-proxy-host') == 'nl.socks.example.com', pg.input_value('#f-proxy-host')
    assert pg.input_value('#f-proxy-port') == '1080'
    pg.locator('#f-proxy-host').scroll_into_view_if_needed(); time.sleep(.2)
    pg.screenshot(path=shots + '15-settings-proxy.png')
    pg.select_option('#f-proxy-type', '')
    pg.click('.page-head [data-act=save-settings]'); time.sleep(.5)
    # import checks: extensions typed freely are cleaned on save
    pg.click('[data-act=set-tab][data-tab=library]')
    pg.fill('#f-rejectedExtensions', 'URL, *.iso')
    pg.fill('#f-minFreeSpaceMB', '200')
    pg.click('.page-head [data-act=save-settings]'); time.sleep(.8)
    pg.goto(BASE + '#/settings/library'); pg.wait_for_selector('#f-rejectedExtensions'); time.sleep(.3)
    assert pg.input_value('#f-rejectedExtensions') == '.url, .iso', pg.input_value('#f-rejectedExtensions')
    assert pg.input_value('#f-minFreeSpaceMB') == '200'
    pg.locator('#f-rejectedExtensions').scroll_into_view_if_needed(); time.sleep(.2)
    pg.screenshot(path=shots + '16-settings-library.png')
    pg.fill('#f-rejectedExtensions', '')
    pg.click('.page-head [data-act=save-settings]'); time.sleep(.5)
    # ---- quality profile: opened and saved, it stays as it is, that of the list "Preferred version" of two betas too
    settings = lambda: pg.evaluate("api('GET', '/settings')")
    def change(**k):
        pg.evaluate("(k) => api('GET', '/settings').then((s) => api('PUT', '/settings', { ...s, ...k }))", k)
    def quality():
        pg.goto(BASE + '#/settings/quality'); pg.reload(); pg.wait_for_selector('#p-terms')
        return pg.inner_text('#set-body')
    quality(); pg.click('.page-head [data-act=save-settings]'); time.sleep(.5)
    was = settings()  # its empty lists and the order of its qualities as the page writes them
    of_list = {**was['profile'], 'preferredLanguages': ['Original'], 'multiCountsAs': ['French', 'Original'], 'preferred': [{'term': 'remux', 'score': 7}]}
    for profile in (was['profile'], of_list):
        change(profile=profile); before = settings()
        assert 'Version préférée' not in quality() and pg.input_value('#f-profile-preferredLanguages') == ', '.join(profile['preferredLanguages'])
        pg.click('.page-head [data-act=save-settings]'); time.sleep(.5)
        assert settings() == before, (settings(), before)
    # nothing on the page supposes that the user is French, whatever the language
    english = {**was['profile'], 'preferredLanguages': ['English'], 'multiCountsAs': ['English', 'Original'], 'preferred': []}
    hints = {'es': 'Rechaza las releases que no tienen ninguno de estos idiomas.', 'de': 'Lehnt Releases ab, die keine dieser Sprachen enthalten.',
             'it': 'Rifiuta le release', 'pt': 'nenhum destes idiomas', 'pt-br': 'nenhum desses idiomas', 'en': 'none of these languages', 'fr': 'aucune de ces langues'}
    for lang, hint in hints.items():
        change(profile=english, uiLanguage=lang)
        text = quality()
        values = ' '.join(pg.evaluate("[...document.querySelectorAll('#set-body input, #set-body textarea')].map((x) => x.value + ' ' + x.placeholder)"))
        assert hint in text, (lang, text)
        assert not re.search('fran[cç]|franz|french|\\bV[FO]\\b', text + values, re.I), (lang, text)
        pg.screenshot(path=shots + f'16-settings-quality-{lang}.png', full_page=True)
    change(uiLanguage=was['uiLanguage']); change(**was); quality()  # the subtitles follow the language of the interface
    now = settings(); assert now == was, [(k, was.get(k), now.get(k)) for k in {**was, **now} if was.get(k) != now.get(k)]
    pg.goto(BASE + '#/activity'); pg.wait_for_selector('#act table'); time.sleep(.3)
    pg.screenshot(path=shots + '18-history.png')

    # ---- people: search by name, and page of a person
    pg.goto(BASE + '#/discover'); pg.wait_for_selector('#disc .poster')
    pg.click('[data-act=disc-kind][data-kind=person]'); pg.wait_for_selector('#disc .person-card'); all_rows()
    row = lambda i: [c.split('\n')[-2:] for c in pg.locator(f'#disc .drow >> nth={i} >> .person-card').all_inner_texts()]
    assert pg.locator('#disc .drow h2').all_inner_texts() == ['Acteurs et actrices', 'Réalisateurs et réalisatrices', 'Compositeurs et compositrices', 'Scénaristes']
    assert [n for n, _ in row(1)] == ['Christopher Nolan', 'David Lynch', 'Lana Wachowski', 'Hayao Miyazaki', 'Quentin Tarantino', 'Bong Joon Ho', 'Lilly Wachowski'], row(1)
    assert row(1)[1][1] == 'Mulholland Drive · Blue Velvet · Twin Peaks' and row(2)[0] == ['Hans Zimmer', 'Inception · Interstellar'], (row(1), row(2))
    pg.screenshot(path=shots + '19c-people-rows.png')
    pg.click('[data-act=disc-mode][data-mode=popular]'); pg.wait_for_selector('#disc .person-card'); all_rows(); time.sleep(.3)
    assert 'David Lynch' not in pg.inner_text('#disc') and row(1)[0][0] == 'Christopher Nolan', row(1)  # films only
    pg.click('[data-act=disc-mode][data-mode=trending]'); pg.wait_for_selector('#disc .person-card:has-text("David Lynch")')
    pg.fill('#lookup', 'kurosawa'); pg.wait_for_selector('.person-card:has-text("Kurosawa")')
    cards = pg.locator('.person-card').all_inner_texts()
    assert len(cards) == 2 and 'Les Sept Samouraïs · Ran' in cards[0] and 'Réalisation' in cards[0] and 'KK' in cards[1] and 'Cure' in cards[1], cards
    pg.screenshot(path=shots + '19-people.png')
    pg.click('.person-card >> nth=0'); pg.wait_for_selector('.person-head')
    assert pg.evaluate('location.hash') == '#/person/5026' and pg.inner_text('#nav .active').strip() == 'Découvrir'
    groups = lambda: [(h.inner_text().split()[0], h.evaluate('(h) => h.parentElement.querySelectorAll(".poster:not([hidden])").length')) for h in pg.locator('#person .drow:not([hidden]) h2').all()]
    assert groups() == [('Réalisation', 2), ('Interprétation', 1), ('Scénario', 1), ('Montage', 1)], groups()
    assert pg.locator('#person .poster .t').first.inner_text() == 'Les Sept Samouraïs' and not pg.query_selector('#person .chips')
    # back to the search, as it was
    pg.click('[data-act=go-back]'); pg.wait_for_selector('.person-card:has-text("Kurosawa")')
    assert pg.input_value('#lookup') == 'kurosawa' and pg.locator('.person-card').count() == 2
    pg.click('.person-card >> nth=1'); wait_text(pg, '#person', 'Aucun film ni aucune série')
    # a new search from the page of a person; films and series, one at a time or together
    pg.fill('#lookup', 'nobody of this name'); wait_text(pg, '#disc', 'Aucune personne trouvée')
    pg.fill('#lookup', 'lynch'); pg.click('.person-card:has-text("David Lynch")'); pg.wait_for_selector('.person-head')
    assert groups() == [('Réalisation', 3), ('Interprétation', 1), ('Scénario', 1), ('Son', 1)], groups()
    text = pg.inner_text('#person'); assert 'Gordon Cole' in text and 'Late Show' not in text, text
    pg.click('[data-act=person-kind][data-kind=tv]'); assert groups() == [('Réalisation', 1), ('Interprétation', 1), ('Scénario', 1)], groups()
    pg.click('[data-act=person-kind][data-kind=movie]'); assert groups() == [('Réalisation', 2), ('Son', 1)], groups()
    pg.click('[data-act=person-kind][data-kind=""]'); assert len(groups()) == 4
    pg.screenshot(path=shots + '19b-person.png')
    # a title added from there is in the library, and marked as such
    drive = '#person .poster[data-id="1018"]'
    pg.hover(drive); pg.click(drive + ' .add'); pg.wait_for_selector(drive + ' .badge.lib')
    assert pg.evaluate("fetch('/api/movies').then(r => r.json()).then(l => l.find(m => m.tmdbId === 1018)?.title)") == 'Mulholland Drive'
    wait_text(pg, '#toasts', 'Mulholland Drive'); time.sleep(.3)
    pg.click(drive + ' .img'); pg.wait_for_selector('.hero'); assert 'Mulholland Drive' in pg.inner_text('.hero')
    pg.go_back(); pg.wait_for_selector(drive + ' .badge.lib')
    pg.evaluate("fetch('/api/movies/1018?files=0', {method: 'DELETE', headers: {'X-Cinearr': '1'}})")
    # nobody, then TMDB that does not answer: a clear message, and the search stays
    seen = len(errors)
    pg.goto(BASE + '#/person/424242'); wait_text(pg, '#person', 'Impossible d’afficher cette personne')
    pg.fill('#lookup', 'down'); wait_text(pg, '#disc', 'HTTP 503')
    del errors[seen:]  # the answers of the API
    pg.click('[data-act=disc-kind][data-kind=movie]'); pg.wait_for_selector('#disc .drow')

    # ---- series
    pg.goto(BASE + '#/discover'); pg.wait_for_selector('#disc .poster')
    pg.click('[data-act=disc-kind][data-kind=tv]')
    pg.wait_for_selector('#disc .poster[data-kind=tv]')
    assert [r['title'] for r in rows_of('trending')][1:] == ['Action & Aventure', 'Sci-Fi & Fantasy', 'Drama', 'Mystery'], rows_of('trending')
    pg.click('[data-act=disc-mode][data-mode=popular]'); pg.wait_for_selector('#disc .drow'); time.sleep(.3)
    assert len(rows_of('popular')) == 4
    pg.click('[data-act=disc-mode][data-mode=trending]'); pg.wait_for_selector('#disc .poster[data-kind=tv]'); all_rows(); time.sleep(.5)
    assert 'Future Show' not in pg.inner_text('#disc'), 'unaired series listed'
    pg.screenshot(path=shots + '20-discover-series.png')
    pg.fill('#lookup', 'twin')
    pg.wait_for_selector('#disc-title:has-text("twin")')
    pg.click('#disc .poster[data-id="1920"]')
    pg.wait_for_selector('.preview-poster')
    time.sleep(.3)
    pg.screenshot(path=shots + '21-preview-series.png')
    pg.click('[data-addnow]')
    pg.wait_for_selector('#disc .poster[data-id="1920"] .badge.lib')
    assert pg.evaluate('location.hash').startswith('#/discover'), pg.evaluate('location.hash')
    pg.click('#disc .poster[data-id="1920"]')
    pg.wait_for_selector('table.eps')
    time.sleep(.6)
    pg.screenshot(path=shots + '22-series-page.png')
    pg.click('[data-act=season][data-n="2"]')
    for e in (1, 2, 3):
        pg.click(f'[data-act=ep-check][data-k="2:{e}"]')
    wait_text(pg, '.ep-toolbar', '3')
    assert pg.is_disabled('[data-act=ep-manual-sel]'), 'manual search must need a single episode'
    pg.screenshot(path=shots + '23-series-selection.png')
    pg.click('[data-act=ep-auto]')
    for _ in range(120):
        txt = pg.inner_text('table.eps')
        if txt.count('Disponible') >= 3:
            break
        time.sleep(1)
    else:
        raise AssertionError('episodes not imported: ' + pg.inner_text('table.eps')[:400])
    time.sleep(.5)
    pg.screenshot(path=shots + '24-series-available.png')
    pg.click('[data-act=ep-manual][data-season="2"][data-episode="1"]')
    pg.wait_for_selector('.modal table', timeout=60000)
    pg.screenshot(path=shots + '25-episode-manual.png')
    pg.keyboard.press('Escape')
    pg.click('[data-act=season-manual]')
    pg.wait_for_selector('.modal table', timeout=60000)
    assert 'S02' in pg.inner_text('.modal')
    pg.screenshot(path=shots + '26-season-manual.png')
    pg.keyboard.press('Escape')
    pg.click('[data-act=ep-play][data-season="2"][data-episode="1"]'); time.sleep(1)
    # unfolded episode: cast, subtitles, own site, file import
    pg.click('[data-act=ep-open][data-k="2:1"]')
    pg.wait_for_selector('.ep-detail .person')
    assert 'Kyle MacLachlan' in pg.inner_text('.ep-detail')
    # ---- menu of a portrait, from an episode then from a film
    menu, entries = pg.locator('.person-menu'), lambda: pg.locator('.person-menu [role=menuitem]').all_inner_texts()
    def open_menu(name, id):
        pg.locator('.person', has_text=name).first.click(); pg.wait_for_selector('.person-menu')
        assert pg.get_attribute('.person-menu a', 'href') == '#/person/' + id
    open_menu('David Lynch', '5602')
    pg.wait_for_selector('.person-menu a[target=_blank]')
    assert entries() == ['Découvrir ses films et séries', 'Voir la page Wikipédia'], entries()
    assert pg.get_attribute('.person-menu a[target=_blank]', 'href') == 'https://en.wikipedia.org/wiki/David_Lynch'  # none in French
    pg.screenshot(path=shots + '23b-person-menu.png')
    pg.click('.person-menu a'); pg.wait_for_selector('.person-head:has-text("David Lynch")'); assert not menu.count()
    pg.click('[data-act=go-back]'); pg.wait_for_selector('table.eps')
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('.credits .person')
    # TMDB slow to answer: the menu is there at once
    slow = []
    pg.route('**/api/people/6193/wikipedia', lambda r: slow.append(r))
    open_menu('Leonardo DiCaprio', '6193')
    assert entries() == ['Découvrir ses films et séries', 'Voir la page Wikipédia'] and pg.query_selector('.person-menu [aria-disabled] .spinner')
    pg.click('.person-menu [aria-disabled]', force=True); assert menu.count() == 1  # nothing to open yet
    slow[0].continue_(); pg.wait_for_selector('.person-menu a[target=_blank]')
    assert pg.get_attribute('.person-menu a[target=_blank]', 'href') == 'https://fr.wikipedia.org/wiki/Leonardo_DiCaprio'
    pg.unroute('**/api/people/6193/wikipedia')
    # outside the window of Cinearr
    pg.context.route('https://fr.wikipedia.org/**', lambda r: r.fulfill(body='page'))
    with pg.context.expect_page() as page:
        pg.click('.person-menu a[target=_blank]')
    assert page.value.url == 'https://fr.wikipedia.org/wiki/Leonardo_DiCaprio' and pg.evaluate('location.hash') == '#/movie/27205'
    page.value.close(); assert not menu.count()
    # on Wikidata without a page in these languages, then unknown to Wikidata: no entry
    for name, id in [('Marion Cotillard', '8293'), ('Christopher Nolan', '525')]:
        open_menu(name, id); pg.wait_for_selector('.person-menu [aria-disabled]', state='detached')
        assert entries() == ['Découvrir ses films et séries'], entries()
        pg.locator('.person', has_text=name).first.click(); assert not menu.count()  # the same portrait closes it
    # closed by Escape, a click elsewhere, the scroll, another page; not by the page being drawn again
    open_menu('Leonardo DiCaprio', '6193'); pg.keyboard.press('Escape'); assert not menu.count()
    open_menu('Leonardo DiCaprio', '6193'); pg.click('.credits h2'); assert not menu.count()
    open_menu('Leonardo DiCaprio', '6193'); pg.evaluate("state.refresh(); $('#view')._html = ''; state.refresh()"); time.sleep(.2); assert menu.count() == 1
    pg.keyboard.press('Escape'); assert pg.evaluate("document.activeElement.dataset.id") == '6193'
    open_menu('Leonardo DiCaprio', '6193'); pg.mouse.wheel(0, -60); pg.wait_for_selector('.person-menu', state='detached')
    # from the keyboard
    pg.keyboard.press('Enter'); pg.wait_for_selector('.person-menu a[target=_blank]')
    focused = lambda: pg.evaluate("document.activeElement.innerText.trim()")
    assert focused() == 'Découvrir ses films et séries', focused()
    pg.keyboard.press('ArrowDown'); assert focused() == 'Voir la page Wikipédia'
    pg.keyboard.press('ArrowDown'); assert focused() == 'Découvrir ses films et séries'
    pg.keyboard.press('ArrowUp'); assert focused() == 'Voir la page Wikipédia'
    pg.keyboard.press('Home'); pg.keyboard.press('Enter'); pg.wait_for_selector('.person-head'); assert pg.evaluate('location.hash') == '#/person/6193'
    pg.go_back(); pg.wait_for_selector('.credits .person')
    # whole at the edges of the window
    full = pg.viewport_size
    for w, h in [(1000, 560), (420, 700)]:
        pg.set_viewport_size({'width': w, 'height': h}); time.sleep(.2)
        for name in ('Leonardo DiCaprio', 'Christopher Nolan'):
            for block in ('end', 'start'):
                person = pg.locator('.credits .person', has_text=name).first
                person.evaluate("(x, block) => x.scrollIntoView({ block, inline: 'end' })", block); time.sleep(.2)
                box = person.bounding_box(); pg.mouse.click(min(box['x'] + box['width'], w) - 2, min(box['y'] + box['height'], h) - 2)
                pg.wait_for_selector('.person-menu'); at = menu.bounding_box()
                assert at['x'] >= 0 and at['y'] >= 0 and at['x'] + at['width'] <= w and at['y'] + at['height'] <= h, (w, h, name, block, at)
                pg.keyboard.press('Escape')
    pg.set_viewport_size(full)
    pg.goto(BASE + '#/series/1920'); pg.wait_for_selector('table.eps')
    pg.screenshot(path=shots + '26b-episode-panel.png')
    pg.click('.ep-detail [data-act=sub-import]')
    pg.wait_for_selector('#imp-file')
    srt = '/tmp/cinearr-e2e-sub.srt'
    open(srt, 'w').write('1\n00:00:01,000 --> 00:00:02,000\nBonjour\n')
    pg.set_input_files('#imp-file', srt)
    pg.select_option('#imp-lang', 'fr')
    pg.click('.modal [data-yes]')
    wait_text(pg, '.ep-detail', 'ajouté depuis un fichier', 15)
    pg.screenshot(path=shots + '26c-subtitle-imported.png')
    # subtitle chosen before the launch: the French file, then none
    pg.wait_for_selector('#ep-sub-2-1')
    assert pg.input_value('#ep-sub-2-1') == '0', pg.input_value('#ep-sub-2-1')  # French first (preferred)
    pg.click('.ep-detail [data-act=ep-play]'); time.sleep(1)
    played = open(ARGS).read()
    # the chosen file is shown first, VLC keeps the others of the folder
    assert '.fr.srt' in played and '--sub-file=' in played and '--no-sub-autodetect-file' not in played, played
    pg.select_option('#ep-sub-2-1', 'none')
    time.sleep(3.5)  # a periodic redraw keeps the choice
    assert pg.input_value('#ep-sub-2-1') == 'none', 'choice lost on redraw'
    pg.click('.ep-detail [data-act=ep-play]'); time.sleep(1)
    played = open(ARGS).read()
    assert '--sub-language=none' in played and '--sub-file=' not in played, played
    pg.screenshot(path=shots + '26d-subtitle-choice.png')
    # the page does not jump back up while the user reads the episodes
    pg.evaluate("document.getElementById('view').scrollTop = document.getElementById('view').scrollHeight")
    bottom = pg.evaluate("document.getElementById('view').scrollTop")
    assert bottom > 100, bottom
    time.sleep(4)
    assert pg.evaluate("document.getElementById('view').scrollTop") == bottom, 'scroll moved by a redraw'
    pg.goto(BASE + '#/library/series'); pg.wait_for_selector('#lib .poster'); time.sleep(.3)
    pg.screenshot(path=shots + '27-library-series.png')
    pg.click('[data-act=lib-kind][data-k=films]'); pg.wait_for_selector('#lib .poster')
    pg.screenshot(path=shots + '28-library-films.png')
    # sort: an icon alone until a sort is chosen; the same sort again reverses it
    assert pg.inner_text('#lib-sort-btn').strip() == '', pg.inner_text('#lib-sort-btn')
    assert pg.inner_text('#scan-btn').strip() == '', 'text on the update button'
    pg.click('#lib-sort-btn'); pg.wait_for_selector('#lib-sort .menu:not([hidden])')
    assert pg.inner_text('#lib-sort .menu [data-k=""]') == 'Sans tri'
    pg.click('[data-act=lib-sort][data-k=decade]'); pg.wait_for_selector('#lib .lib-group')
    wait_text(pg, '#lib', 'Années 2010')
    assert "Par décennie de sortie" in pg.inner_text('#lib-sort-btn') and "récents d’abord" in pg.inner_text('#lib-sort-btn')
    pg.screenshot(path=shots + '28b-library-sort.png')
    pg.click('#lib-sort-btn'); pg.click('[data-act=lib-sort][data-k=decade]')
    wait_text(pg, '#lib-sort-btn', "anciens d’abord")
    # sort and filter together
    pg.fill('#lib-text', 'incep'); wait_text(pg, '#lib', 'Années 2010')
    assert pg.locator('#lib .poster').count() >= 1
    pg.fill('#lib-text', '')
    pg.click('#lib-sort-btn'); pg.click('[data-act=lib-sort][data-k=country]'); wait_text(pg, '#lib', 'États-Unis')
    pg.click('#lib-sort-btn'); pg.click('[data-act=lib-sort][data-k=title]'); wait_text(pg, '#lib-sort-btn', 'A → Z')
    assert not pg.query_selector('#lib .lib-group')
    pg.click('#lib-sort-btn'); pg.click('[data-act=lib-sort][data-k=""]')
    assert pg.inner_text('#lib-sort-btn').strip() == '' and not pg.query_selector('#lib .lib-group')
    # the series are sorted too
    pg.click('[data-act=lib-kind][data-k=series]'); pg.wait_for_selector('#lib .poster')
    pg.click('#lib-sort-btn'); pg.click('[data-act=lib-sort][data-k=genre]'); pg.wait_for_selector('#lib .lib-group')
    pg.click('#lib-sort-btn'); pg.click('[data-act=lib-sort][data-k=""]')
    pg.click('[data-act=lib-kind][data-k=films]'); pg.wait_for_selector('#lib .poster')
    pg.click('#scan-btn'); wait_text(pg, '#toasts', 'Bibliothèque mise à jour', 20)
    pg.wait_for_timeout(300); pg.screenshot(path=shots + '29-library-scan.png')

    # ---- own subtitle site: offered in the subtitle search of an episode
    pg.goto(BASE + '#/settings/subtitles'); pg.wait_for_selector('#sub-providers .item')
    pg.click('[data-act=sub-add]'); pg.wait_for_selector('[data-pick-sub=gestdown]')
    pg.screenshot(path=shots + '27b-subtitle-catalog.png')
    pg.click('[data-pick-sub=custom-link]'); pg.wait_for_selector('[data-sf=url]')
    pg.fill('[data-sf=name]', 'MesSousTitres'); pg.fill('[data-sf=url]', 'https://subs.example.org/search?q={query}')
    pg.click('.modal [data-save]'); wait_text(pg, '#sub-providers', 'MesSousTitres')
    pg.goto(BASE + '#/series/1920'); pg.wait_for_selector('table.eps')
    pg.click('[data-act=season][data-n="2"]')
    pg.click('.ep-acts [data-act=ep-subs][data-season="2"][data-episode="1"]')
    pg.wait_for_selector('.sub-extra a.btn')
    href = pg.get_attribute('.sub-extra a.btn', 'href')
    assert href == 'https://subs.example.org/search?q=Twin+Peaks+S02E01', href
    pg.screenshot(path=shots + '27c-subtitle-sites.png')
    pg.keyboard.press('Escape')

    # ---- import lists: a JSON list added in the settings is read at once
    pg.goto(BASE + '#/settings/lists'); pg.wait_for_selector('#import-lists [data-act=list-add]')
    pg.click('[data-act=list-add]'); pg.wait_for_selector('[data-pick-list=letterboxd]')
    pg.screenshot(path=shots + '29b-list-kinds.png')
    pg.click('[data-pick-list=custom]'); pg.wait_for_selector('.modal [data-lf=url]')
    pg.fill('.modal [data-lf=url]', info['lists'] + '/watchlist.json')
    pg.click('.modal [data-test]'); wait_text(pg, '#list-cfg-res', 'peut être lue')
    pg.click('.modal [data-save]')
    wait_text(pg, '#import-lists', '2 titres', 20)
    assert '1 introuvable sur TMDB' in pg.inner_text('#import-lists'), pg.inner_text('#import-lists')
    lists = pg.evaluate("fetch('/api/settings').then(r => r.json()).then(s => s.importLists)")
    assert len(lists) == 1 and lists[0]['id'] and lists[0]['name'] == 'Liste JSON', lists
    pg.screenshot(path=shots + '29c-lists.png')
    # a CSV file exported from Letterboxd
    pg.set_input_files('#list-file', files=[{'name': 'watchlist.csv', 'mimeType': 'text/csv',
        'buffer': b'Date,Name,Year,Letterboxd URI\n2024-01-02,Inception,2010,https://boxd.it/1\n'}])
    pg.click('[data-act=list-file]')
    wait_text(pg, '#list-file-state', '1 titre', 20)
    assert 'watchlist.csv' in pg.inner_text('#list-file-state')

    # ---- recycle bin: films put back in the library, one that is no longer there and
    #      another version of one that is
    rbin = os.path.join(info['library'], '.cinearr-recycle')
    movie = lambda id: pg.evaluate("id => fetch('/api/movies').then(r => r.json()).then(l => l.find(m => m.tmdbId === id))", id)
    with open('internal/mediainfo/testdata/hdr/hdr10.mkv', 'rb') as f:
        hdr = f.read()
    def binned(*names):
        for n in names:
            d = os.path.join(rbin, '2026-12-03', n.split(' [')[0])
            os.makedirs(d, exist_ok=True)
            with open(os.path.join(d, n + '.mkv'), 'wb') as f:
                f.write(hdr); f.truncate(len(n) << 16)
        if '#/settings' in pg.url:
            pg.click('[data-act=set-tab][data-tab=general]'); pg.wait_for_selector('#recycle-box', state='detached')
        pg.goto(BASE + '#/settings/recycle'); pg.click('[data-act=set-tab][data-tab=recycle]')
        pg.wait_for_selector('#recycle-box table')
    assert not movie(603) and not movie(680), 'the films are already in the library'
    # a film that is no longer in the library: no question
    binned('Matrix (1999) [Bluray-1080p]')
    assert pg.is_disabled('#recycle-restore')
    pg.click('[data-act=recycle-check]'); pg.click('#recycle-restore')
    wait_text(pg, '#toasts', '1 titre restauré'); wait_text(pg, '#recycle-box', 'La corbeille est vide.')
    assert not pg.query_selector('.modal')
    before = movie(603)['file']
    assert movie(603)['status'] == 'available' and os.path.exists(before['path']), movie(603)
    # its name says nothing of HDR, its content does
    pg.goto(BASE + '#/movie/603'); pg.wait_for_selector('.tag.q + .tag.h')
    assert before['hdr'] == ['HDR10'] and pg.inner_text('.tag.q + .tag.h') == 'HDR10', before
    binned('Pulp Fiction (1994) [DVD]', 'Pulp Fiction (1994) [Bluray-720p]', 'Matrix (1999) [WEBDL-720p]', 'Nobody Knows It (2003)')
    pg.click('[data-act=recycle-all]'); pg.click('#recycle-restore')
    # two versions of the same film: one is chosen
    pg.wait_for_selector('.modal .version'); pg.wait_for_timeout(250)
    assert pg.inner_text('.modal h2') == 'Plusieurs versions du même titre' and pg.is_disabled('.modal [data-yes]')
    assert pg.locator('.modal .version').count() == 2
    pg.screenshot(path=shots + '29e-recycle-same.png')
    pg.click('.modal .version:has-text("Bluray-720p") input'); pg.click('.modal [data-yes]')
    # the film that has another version in the library: both are shown, nothing has moved
    pg.wait_for_selector('.modal .swap'); pg.wait_for_timeout(250); text = pg.inner_text('.modal')
    for part in ('Déjà dans la bibliothèque', 'changent de place', 'Matrix (1999)', os.path.basename(before['path']), 'WEBDL-720p', 'Restaurer seulement les autres'):
        assert part in text, (part, text)
    assert pg.locator('.modal .swap').count() == 1 and not movie(680)
    pg.screenshot(path=shots + '29f-recycle-replace.png')
    pg.click('.modal [data-others]')
    pg.wait_for_selector('.modal .bad-text'); pg.wait_for_timeout(250); text = pg.inner_text('.modal')
    assert '1 titre restauré' in text and 'Nobody Knows It' in text and 'identifié' in text, text
    pg.screenshot(path=shots + '29g-recycle-failed.png')
    pg.keyboard.press('Escape')
    assert movie(680)['file']['qualityName'] == 'Bluray-720p', movie(680)
    assert movie(603)['file'] == before
    # then the two versions of Matrix change places, twice
    for name in ('WEBDL-720p', os.path.basename(before['path'])):
        pg.click(f'#recycle-box tr:has-text("{name}") [data-act=recycle-check]'); pg.click('#recycle-restore')
        pg.wait_for_selector('.modal .swap'); assert not pg.query_selector('.modal [data-others]')
        pg.click('.modal [data-yes]'); pg.wait_for_selector('.modal', state='detached')
        wait_text(pg, '#toasts', '1 titre restauré')
        assert name in movie(603)['file']['path'], movie(603)
        pg.wait_for_timeout(200)
    assert os.path.exists(before['path']) and movie(603)['file']['path'] == before['path']
    for id in (603, 680):
        pg.evaluate("id => fetch('/api/movies/' + id + '?files=false', {method: 'DELETE', headers: {'X-Cinearr': '1'}})", id)
    shutil.rmtree(rbin)
    for d in ('Matrix (1999)', 'Pulp Fiction (1994)'):
        shutil.rmtree(os.path.join(info['library'], d))

    # ---- its content, deletion of a selection, then of everything
    old = os.path.join(rbin, '2026-12-01', 'Old Film (1999)', 'Old Film (1999).mkv')
    other = os.path.join(rbin, '2026-12-02', 'Other Film (2001)', 'Other Film (2001).mkv')
    for p, n in [(old, 3 << 20), (old[:-4] + '.fr.srt', 2048), (other, 1 << 20)]:
        os.makedirs(os.path.dirname(p), exist_ok=True)
        with open(p, 'wb') as f:
            f.truncate(n)
    pg.click('[data-act=set-tab][data-tab=general]'); pg.wait_for_selector('#recycle-box', state='detached')
    pg.click('[data-act=set-tab][data-tab=recycle]'); pg.wait_for_selector('#recycle-box table')
    assert pg.locator('#recycle-box tbody tr').count() == 2
    assert '2 éléments' in pg.inner_text('#recycle-total'), pg.inner_text('#recycle-total')
    assert '+ 1 fichier associé' in pg.inner_text('#recycle-box'), pg.inner_text('#recycle-box')
    assert pg.is_disabled('#recycle-delete')
    pg.click('[data-act=recycle-check][data-id*="Old Film"]')
    assert not pg.is_disabled('#recycle-delete')
    pg.screenshot(path=shots + '29d-recycle.png')
    pg.click('#recycle-delete'); pg.wait_for_selector('.modal [data-yes]')
    assert 'définitivement' in pg.inner_text('.modal'), pg.inner_text('.modal')
    pg.click('.modal [data-yes]')
    for _ in range(100):
        if pg.locator('#recycle-box tbody tr').count() == 1:
            break
        time.sleep(.1)
    assert pg.locator('#recycle-box tbody tr').count() == 1, pg.inner_text('#recycle-box')
    assert not os.path.exists(old) and not os.path.exists(old[:-4] + '.fr.srt') and os.path.exists(other)
    pg.click('[data-act=recycle-empty]'); pg.wait_for_selector('.modal [data-yes]')
    pg.click('.modal [data-yes]')
    wait_text(pg, '#recycle-box', 'La corbeille est vide.')
    assert not os.path.exists(rbin), 'the empty recycle bin is still there'

    # ---- integrated torrent client (beta): a real download from a real
    # peer, the import, then seeding, stop, seed again and removal
    pg.goto(BASE + '#/settings/client'); pg.wait_for_selector('[data-act=dc-kind][data-kind=builtin]')
    assert pg.inner_text('[data-act=dc-kind][data-kind=builtin]') == 'Intégré (bêta)'
    assert not pg.query_selector('#dc-notify') and not os.path.exists(info['notifications']), 'notification with another client'
    pg.click('[data-act=dc-kind][data-kind=builtin]'); pg.wait_for_selector('#dc-port')
    assert not pg.query_selector('#dc-url')
    assert not pg.is_checked('#dc-notify') and 'Me prévenir quand un téléchargement est terminé' in pg.inner_text('#dc-form'), 'notification'
    pg.check('#dc-notify')
    pg.fill('#dc-save', info['btDownloads']); pg.fill('#dc-port', '7991')
    assert pg.is_checked('#dc-dht') and pg.is_checked('#dc-utp'), 'the DHT or µTP is off by default'
    assert pg.is_checked('#dc-portmap') and 'Ouvrir le port automatiquement' in pg.inner_text('#dc-form'), 'opening of the port'
    assert pg.input_value('#dc-enc') == '' and 'Préféré' in pg.inner_text('#dc-enc'), 'encryption'
    pg.click('[data-act=test-client]'); pg.wait_for_selector('#dc-res .ok-text')
    assert 'Client intégré prêt' in pg.inner_text('#dc-res'), pg.inner_text('#dc-res')
    pg.screenshot(path=shots + '29f-builtin-settings.png')
    pg.click('.page-head [data-act=save-settings]'); time.sleep(.8)
    st = pg.evaluate("fetch('/api/settings').then(r => r.json())")
    assert st['downloadClient']['kind'] == 'builtin' and st['downloadClient']['port'] == 7991, st['downloadClient']
    demo = pg.evaluate("fetch('/api/indexers').then(r => r.json())")[0]
    rel = {'guid': 'e2e-real', 'title': 'Inception.2010.1080p.BluRay.x264-REAL', 'downloadUrl': info['realTorrent'],
           'indexerId': demo['id'], 'indexer': demo['name'], 'size': 64 << 20, 'seeders': 1}
    code = pg.evaluate("([u, b]) => fetch(u, {method: 'POST', headers: {'X-Cinearr': '1', 'Content-Type': 'application/json'}, body: JSON.stringify(b)}).then(r => r.status)",
                       ['/api/movies/27205/grab', rel])
    assert code == 200, code
    pg.goto(BASE + '#/downloads'); pg.wait_for_selector('#dl .dl-row [data-act=bt-pause], #dl .dl-row [data-act=bt-stop]', timeout=15000)
    for _ in range(300):
        m = [x for x in pg.evaluate("fetch('/api/movies').then(r => r.json())") if x['tmdbId'] == 27205][0]
        if m['status'] == 'available' and (m.get('file') or {}).get('releaseTitle', '').endswith('-REAL'):
            break
        time.sleep(.2)
    assert m['status'] == 'available' and m['file']['releaseTitle'].endswith('-REAL'), (m['status'], m.get('file'), m.get('statusMessage'))
    assert m['file']['size'] == 64 << 20
    with open(info['notifications']) as f:
        told = f.read()
    assert told == 'Inception | Prêt à regarder | #/movie/27205\n', told
    wait_text(pg, '#dl', 'Partage')
    # one row for the torrent, now a file of the library, with its columns:
    # nothing sent yet is a 0, and the site it comes from stays known
    view = pg.viewport_size
    pg.set_viewport_size({'width': 1600, 'height': view['height']}); time.sleep(.3)
    assert pg.locator('#dl .dl-row').count() == 1, pg.inner_text('#dl')
    cell = lambda c: pg.inner_text(f'#dl .dl-row .c-{c}').strip()
    assert 'Inception (2010)' in cell('name') and 'x264-REAL' in cell('name'), cell('name')
    assert [cell(c) for c in ('size', 'progress', 'state', 'seeds', 'eta', 'uploaded', 'ratio', 'indexer')] == ['64 Mo', '100 %', 'Partage', '0 (1)', '–', '0', '0,00', 'Demo Tracker'], pg.inner_text('#dl .dl-row')
    pg.set_viewport_size(view)
    wait_text(pg, '#dl-top', 'port 7991 ouvert')  # by the fake router
    pg.click('#dl .dl-row .c-size'); wait_text(pg, '#dl', 'Inception · Même fichier que la bibliothèque (aucune place en plus)')
    text = pg.inner_text('#dl .dl-details')
    for part in ('Demo Tracker', 'Public', 'partagé depuis', info['btDownloads']):
        assert part in text, (part, text)
    pg.click('#dl [data-act=dl-tab][data-t=files]'); wait_text(pg, '#dl .dl-details', '.mkv')
    pg.click('#dl [data-act=dl-tab][data-t=trackers]'); wait_text(pg, '#dl .dl-details', 'Fonctionne')
    assert '/announce' not in pg.inner_text('#dl .dl-details'), pg.inner_text('#dl .dl-details')
    # the DHT: a row beside the trackers, its nodes in the banner
    assert re.search(r'DHT\s+(Fonctionne|Pas encore contacté)', pg.inner_text('#dl .dl-details')), pg.inner_text('#dl .dl-details')
    wait_text(pg, '#dl-top', 'DHT : 1 nœud')
    pg.screenshot(path=shots + '29g-builtin-downloads.png')
    pg.click('#dl [data-act=bt-stop]'); wait_text(pg, '#dl .dl-row .tag', 'Terminé')
    assert pg.query_selector('#dl .dl-details'), 'details closed by a refresh'
    pg.click('#dl [data-act=bt-resume]'); wait_text(pg, '#dl .dl-row .tag', 'Partage')
    pg.click('#dl [data-act=bt-remove]'); pg.wait_for_selector('.modal [data-yes]')
    assert not pg.is_checked('#bt-files')
    pg.click('.modal [data-no]')
    pg.click('#dl [data-act=bt-unshare]'); pg.wait_for_selector('.modal [data-yes]')
    assert 'ne libère aucune place' in pg.inner_text('.modal') and 'reste dans la bibliothèque' in pg.inner_text('.modal'), pg.inner_text('.modal')
    pg.click('.modal [data-yes]')
    pg.wait_for_selector('#dl .empty')
    assert not os.path.exists(os.path.join(info['btDownloads'], 'Inception.2010.1080p.BluRay.x264-REAL')), 'sharing files left'
    assert os.path.getsize(m['file']['path']) == 64 << 20, 'the film of the library was touched'

    # ---- the port of the integrated client is no longer opened on the router
    pg.goto(BASE + '#/settings/client'); pg.wait_for_selector('#dc-portmap'); pg.uncheck('#dc-portmap')
    pg.click('.page-head [data-act=save-settings]'); time.sleep(.8)
    assert pg.evaluate("fetch('/api/settings').then(r => r.json())")['downloadClient']['noPortMap'] is True
    pg.goto(BASE + '#/downloads'); wait_text(pg, '#dl-top', 'à l’écoute sur le port 7991')
    pg.goto(BASE + '#/settings/client'); pg.wait_for_selector('#dc-portmap'); assert not pg.is_checked('#dc-portmap')
    pg.uncheck('#dc-notify'); pg.click('.page-head [data-act=save-settings]'); time.sleep(.8)
    assert 'notify' not in pg.evaluate("fetch('/api/settings').then(r => r.json())")['downloadClient']

    # ---- many torrents: filter, sort, scroll and details stay across the
    # refreshes, the sort across the visits
    many = [{'hash': f'{i:040X}', 'name': f'Release.{i}', 'state': ('downloading', 'seeding', 'paused', 'completed', 'error')[i % 5], 'size': (i * 37 % 200 + 1) << 30,
             'progress': 1 if i % 5 in (1, 3) else .5, 'done': i % 5 in (1, 3), 'paused': i % 5 == 2, 'integrated': True, 'seeds': 1, 'peers': 2, 'swarmSeeds': 3, 'downRate': i, 'upRate': 1,
             'eta': -1, 'ratio': 1, 'added': f'2026-01-01T{i // 60:02d}:{i % 60:02d}:00Z', 'error': 'disque plein' if i % 5 == 4 else ''} for i in range(200)]
    for i, x in enumerate(many):  # some with nothing sent, some for which the client or Cinearr does not know
        if i % 4: x['uploaded'] = (i * 53 % 200) << 20 if i % 4 != 1 else 0
        if i % 3: x['indexer'] = ('Zoo', 'alpha', 'Beta')[i // 3 % 3]
    pg.route('**/api/torrents', lambda r: (many[0].update(downRate=many[0]['downRate'] + 1024), r.fulfill(json={'torrents': many, 'integrated': True, 'port': 1, 'freeable': 0})))
    names = lambda: [x.split(chr(10))[0] for x in pg.locator('#dl .dl-row .rel-title').all_inner_texts()]
    pg.goto(BASE + '#/downloads'); pg.wait_for_selector('#dl .dl-row >> nth=199')
    assert names()[0] == 'Release.195' and '2 (–)' in pg.inner_text('#dl .dl-row .c-peers'), names()[:3]  # in progress first, the most recent first
    assert 'disque plein' in pg.inner_text('#dl .dl-note').lower()
    assert [x.split()[-1] for x in pg.locator('#dl-filters .chip').all_inner_texts()] == ['200', '40', '40', '40', '40', '40']
    pg.click('#dl-filters [data-f=seeding]'); assert pg.locator('#dl .dl-row').count() == 40
    pg.click('#dl [data-act=dl-sort][data-k=size]'); down = names()
    pg.click('#dl [data-act=dl-sort][data-k=size]'); assert names() == down[::-1] and names() != sorted(names()), names()
    order = names()
    row = pg.locator('#dl .dl-row').nth(30); row.scroll_into_view_if_needed(); row.locator('[data-act=dl-open]').click(); pg.wait_for_selector('#dl .dl-details')
    top = pg.evaluate("document.getElementById('view').scrollTop")
    assert top > 0
    time.sleep(3.5)
    assert pg.evaluate("document.getElementById('view').scrollTop") == top and names() == order and pg.locator('#dl .dl-details').count() == 1, 'state lost by a refresh'
    pg.goto(BASE + '#/activity'); pg.reload(); pg.goto(BASE + '#/downloads'); pg.wait_for_selector('#dl .dl-row >> nth=199')
    assert pg.get_attribute('#dl th.c-size', 'aria-sort') == 'ascending'
    pg.click('#dl [data-act=dl-sort][data-k=size]'); assert names()[0] == 'Release.195', names()[:3]
    # the amount sent and the indexer sort both ways, what is not known last
    pg.set_viewport_size({'width': 1920, 'height': view['height']}); time.sleep(.3)
    cells = lambda c: [x.strip() for x in pg.locator(f'#dl .dl-row .c-{c}').all_inner_texts()]
    sent = lambda: [0 if x == '0' else None if x == '–' else int(x.split()[0]) for x in cells('uploaded')]
    pg.click('#dl [data-act=dl-sort][data-k=uploaded]')
    known = [x for x in sent() if x is not None]
    assert known == sorted(known, reverse=True) and known[0] > 150 and known[-1] == 0 and sent()[150:] == [None] * 50, sent()
    pg.click('#dl [data-act=dl-sort][data-k=uploaded]')
    assert sent() == known[::-1] + [None] * 50, sent()
    pg.click('#dl [data-act=dl-sort][data-k=indexer]')
    group = [x for i, x in enumerate(cells('indexer')) if not i or cells('indexer')[i - 1] != x]
    assert group == ['alpha', 'Beta', 'Zoo', '–'], group
    pg.screenshot(path=shots + '29h-downloads-columns.png')
    pg.click('#dl [data-act=dl-sort][data-k=indexer]')
    group = [x for i, x in enumerate(cells('indexer')) if not i or cells('indexer')[i - 1] != x]
    assert group == ['Zoo', 'Beta', 'alpha', '–'], group
    pg.click('#dl [data-act=dl-sort][data-k=indexer]')
    # a narrow window: the name of the film stays, the indexer longer than the amount sent
    shown = lambda: [c for c in ('name', 'size', 'up', 'uploaded', 'ratio', 'indexer') if pg.locator(f'#dl thead .c-{c}').evaluate("e => getComputedStyle(e).visibility === 'visible' && e.offsetWidth > 60 || e.offsetWidth > 40 && e.matches('.c-ratio')")]
    for width, want in ((1920, ['name', 'size', 'up', 'uploaded', 'ratio', 'indexer']), (1280, ['name', 'size', 'indexer']), (1000, ['name'])):
        pg.set_viewport_size({'width': width, 'height': view['height']}); time.sleep(.3)
        assert shown() == want and pg.locator('#dl td.c-name').first.evaluate('e => e.offsetWidth') >= 190, (width, shown())
    pg.set_viewport_size(view)
    pg.unroute('**/api/torrents')

    # ---- update notice: a small window at the start, never blocking
    pg.route('**/api/update/notice', lambda r: r.fulfill(status=200, content_type='application/json',
        body='{"newer":true,"latest":"9.9.9"}'))
    pg.route('**/api/update', lambda r: r.fulfill(status=200, content_type='application/json',
        body='{"current":"0.6.4","latest":"9.9.9","newer":true,"url":"https://github.com/Garmubu/cinearr/releases/tag/v9.9.9","installer":true}'))
    pg.goto(BASE + '#/library'); pg.reload(); pg.wait_for_selector('#update-notice', timeout=10000)
    assert 'Une nouvelle version de Cinearr (9.9.9) est disponible' in pg.inner_text('#update-notice'), pg.inner_text('#update-notice')
    assert not pg.query_selector('.modal'), 'the notice must not be a modal'
    pg.screenshot(path=shots + '29e-update-notice.png')
    pg.click('#update-notice [data-act=update-notice-no]')
    assert not pg.query_selector('#update-notice')
    pg.reload(); pg.wait_for_selector('#lib'); time.sleep(3)
    assert not pg.query_selector('#update-notice'), 'shown again after "No" in the same run'
    pg.evaluate("sessionStorage.clear()")
    pg.reload(); pg.wait_for_selector('#update-notice', timeout=10000)
    pg.click('#update-notice [data-act=update-notice-yes]')
    wait_text(pg, '#update-result', '9.9.9')
    assert pg.evaluate('location.hash') == '#/settings/data', pg.evaluate('location.hash')
    assert pg.query_selector('#update-result [data-act=run-update]'), pg.inner_html('#update-result')
    assert not pg.query_selector('#update-notice')
    pg.unroute('**/api/update/notice'); pg.unroute('**/api/update')

    # ---- update channel: switch to the beta with no beta in progress, then
    # the confirmation of the way back names the older stable version
    assert 'Canal de mise à jour : Stable' in pg.inner_text('#version-card'), pg.inner_text('#version-card')
    pg.route('**/api/update/target?channel=beta', lambda r: r.fulfill(status=200, content_type='application/json',
        body='{"channel":"beta","current":"0.6.4","install":false,"downgrade":false,"installer":true,"docker":false}'))
    pg.route('**/api/update/channel?channel=beta', lambda r: r.fulfill(status=200, content_type='application/json',
        body='{"channel":"beta","current":"0.6.4","install":false,"downgrade":false,"installer":true,"docker":false}'))
    pg.click('[data-act=update-channel][data-channel=beta]'); pg.wait_for_selector('.modal [data-yes]')
    assert 'Aucune bêta en cours. Vous serez prévenu à la prochaine.' in pg.inner_text('.modal'), pg.inner_text('.modal')
    pg.click('.modal [data-yes]')
    wait_text(pg, '#channel-result', 'Aucune bêta en cours')
    assert 'Canal de mise à jour : Bêta' in pg.inner_text('#version-card'), pg.inner_text('#version-card')
    pg.screenshot(path=shots + '29f-update-channel.png')
    pg.route('**/api/update/target?channel=stable', lambda r: r.fulfill(status=200, content_type='application/json',
        body='{"channel":"stable","current":"9.9.9_2","latest":"9.9.8","install":true,"downgrade":true,"installer":true,"docker":false}'))
    pg.click('[data-act=update-channel][data-channel=stable]'); pg.wait_for_selector('.modal [data-no]')
    assert 'Vous allez revenir à la version 9.9.8.' in pg.inner_text('.modal'), pg.inner_text('.modal')
    pg.click('.modal [data-no]')
    pg.unroute('**/api/update/target?channel=beta'); pg.unroute('**/api/update/channel?channel=beta')
    pg.unroute('**/api/update/target?channel=stable')

    # ---- Cinearr player: not offered here (Windows installer only)
    pg.goto(BASE + '#/settings/player'); pg.wait_for_selector('.pcard[data-id=vlc]')
    assert not pg.query_selector('.pcard[data-id=cinearr]'), 'Cinearr player offered without its files'
    # where it is installed: first, and chosen as the automatic choice
    seen = []
    def with_cinearr(r):
        seen.append(r.request.url)
        info2 = r.fetch().json()
        info2['players'].insert(0, {'id': 'cinearr', 'name': 'Lecteur Cinearr', 'desc': 'x', 'path': 'C:\\Cinearr\\player\\cinearr-player.exe', 'install': {}})
        if 'kind=&' in r.request.url:
            info2['active'] = {'path': 'C:\\Cinearr\\player\\cinearr-player.exe', 'family': 'cinearr'}; info2.pop('error', None)
        r.fulfill(status=200, content_type='application/json', body=json.dumps(info2))
    pg.route('**/api/players?*', with_cinearr)
    pg.click('.pcard[data-id=mpv]'); pg.wait_for_selector('.pcard[data-id=cinearr]')
    pg.click('.pcard[data-id=cinearr]'); pg.wait_for_selector('.pcard.active[data-id=cinearr]')
    assert seen[-1].endswith('kind=&path='), seen[-1]
    pg.screenshot(path=shots + '29h-cinearr-player.png')
    pg.unroute('**/api/players?*')
    # another player: nothing is said until its program is given, then only when it is not there
    def other_player(path):
        pg.wait_for_selector('.pcard.active[data-id=custom] #m-path')
        pg.fill('#m-path', path); pg.click('[data-act=save-settings]'); wait_text(pg, '#toasts', 'Réglages enregistrés')
        time.sleep(.6)
        return pg.inner_text('#player-res')
    pg.click('.pcard[data-id=custom] b'); pg.wait_for_selector('.pcard.active[data-id=custom] #m-path')
    assert pg.input_value('#m-path') == '' and pg.inner_text('#player-res') == '', pg.inner_text('#player-res')
    pg.screenshot(path=shots + '29i-other-player.png')
    assert other_player('') == ''
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=play]')
    seen = len(errors)
    pg.click('[data-act=play]'); wait_text(pg, '#toasts', 'Aucun lecteur indiqué')
    del errors[seen:]  # the answer of the API
    pg.goto(BASE + '#/settings/player'); pg.wait_for_selector('.pcard[data-id=custom]')
    assert 'introuvable' in other_player('/nowhere/player') and pg.query_selector('#player-res .bad-text')
    assert shutil.which('vlc') in other_player(shutil.which('vlc')) and pg.query_selector('#player-res .ok-text')
    pg.fill('#m-path', '')
    pg.click('.pcard[data-id=vlc]'); pg.wait_for_selector('.pcard.active[data-id=vlc]')
    pg.click('[data-act=save-settings]'); time.sleep(.6)
    # it does not start: another installed player is offered, then used
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=play]')
    assert '+1,2 s' in pg.evaluate('delayTag(1.2)') and '−0,35 s' in pg.evaluate('delayTag(-.35)') and not pg.evaluate('delayTag(0)'), 'delay of a subtitle'
    plays = []
    def play(r):
        plays.append(r.request.url)
        r.fulfill(status=200, content_type='application/json',
                  body='null' if 'player=vlc' in r.request.url else '{"failed":"Le lecteur Cinearr n’a pas pu démarrer.","other":"vlc","otherName":"VLC"}')
    pg.route('**/api/movies/27205/play*', play)
    pg.click('[data-act=play]'); pg.wait_for_selector('.modal [data-yes]')
    assert 'n’a pas pu démarrer' in pg.inner_text('.modal') and 'Ouvrir avec VLC' in pg.inner_text('.modal'), pg.inner_text('.modal')
    pg.click('.modal [data-yes]')
    for _ in range(50):
        if len(plays) > 1: break
        pg.wait_for_timeout(100)  # unlike time.sleep, lets Playwright see the request
    assert len(plays) == 2 and 'player=vlc' in plays[1], plays
    pg.unroute('**/api/movies/27205/play*')

    # ---- watched: by hand, on the pages, in the library and its filters
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=watched]')
    assert 'Marquer comme vu' in pg.inner_text('[data-act=watched]') and not pg.query_selector('.meta .ok-text')
    def films(selector, want):
        for _ in range(50):
            n = len(pg.query_selector_all(selector))
            if n == want:
                return
            time.sleep(.1)
        raise AssertionError(f'{selector}: {n}, not {want}')
    pg.goto(BASE + '#/library/films'); pg.wait_for_selector('#lib .poster')
    pg.click('[data-f=unwatched]'); pg.wait_for_selector('#lib a[href="#/movie/27205"]')
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=watched]')
    pg.click('[data-act=watched]'); pg.wait_for_selector('.meta .ok-text')
    assert 'Marquer comme non vu' in pg.inner_text('[data-act=watched]')
    pg.goto(BASE + '#/library/films'); films('#lib a[href="#/movie/27205"]', 0)  # the filter is kept
    pg.click('[data-f=all]'); pg.wait_for_selector('#lib a[href="#/movie/27205"] .seen')
    pg.screenshot(path=shots + '29j-watched.png')
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('.meta .ok-text')
    pg.click('[data-act=watched]'); pg.wait_for_selector('.meta .ok-text', state='detached')
    sid = pg.evaluate('state.series.find((s) => s.available).tmdbId')
    left = lambda: pg.evaluate('(id) => state.series.find((s) => s.tmdbId === id).unwatched', sid)
    card = f'#lib a[href="#/series/{sid}"] .seen'
    pg.goto(BASE + '#/library/series'); pg.wait_for_selector(card)
    n = left(); assert n > 0 and pg.inner_text(card) == str(n), (n, pg.inner_text(card))
    pg.goto(BASE + f'#/series/{sid}'); pg.wait_for_selector('[data-act=ep-watched]')
    pg.click('[data-act=ep-watched] >> nth=0'); pg.wait_for_selector('[data-act=ep-watched][aria-pressed=true]')
    pg.click('[data-act=season-watched]'); wait_text(pg, '[data-act=season-watched]', 'comme non vue')
    films('[data-act=ep-watched][aria-pressed=false]', 0)
    pg.screenshot(path=shots + '29k-season-watched.png')
    pg.click('[data-act=season-watched]'); films('[data-act=ep-watched][aria-pressed=true]', 0)
    pg.goto(BASE + '#/settings/player'); pg.wait_for_selector('#pl-watched')
    assert pg.is_checked('#pl-watched')
    pg.click('#pl-watched'); pg.click('[data-act=save-settings]'); time.sleep(.6)
    assert pg.evaluate("api('GET', '/settings').then((s) => s.player.noAutoWatched)") is True, 'option not saved'
    pg.goto(BASE + '#/settings/general'); pg.wait_for_selector('#set-body'); pg.goto(BASE + '#/settings/player'); pg.wait_for_selector('#pl-watched')
    assert not pg.is_checked('#pl-watched')
    pg.click('#pl-watched'); pg.click('[data-act=save-settings]'); time.sleep(.6)
    assert pg.evaluate("api('GET', '/settings').then((s) => s.player.noAutoWatched)") is None, 'option not back to its default'

    # ---- the televisions of the network (Salon, by DLNA, and Chambre, a Chromecast), off by default
    casting = lambda: pg.evaluate("api('GET', '/status').then((s) => s.cast)")
    def send(button, to):
        pg.wait_for_selector(button); pg.click(button)
        pg.wait_for_selector('.cast-device', timeout=15000)
        assert [x.split('\n') for x in pg.locator('.cast-device').all_inner_texts()] == [['Chambre', 'Chromecast Ultra'], ['Salon', 'Maker TV 1 · DLNA']]
        pg.click(f'.cast-device:has-text("{to}")'); pg.wait_for_selector('.modal', state='detached', timeout=15000)
        pg.wait_for_selector('#cast-toggle[data-order=pause]:not([disabled])', timeout=15000)
    def slide(sel, value):
        pg.evaluate("([s, v]) => { const el = document.querySelector(s); el.value = v; el.dispatchEvent(new Event('change')); }", [sel, value])
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=open-folder]')
    assert not pg.query_selector('[data-act=cast]') and not pg.is_visible('#cast-bar'), 'television while the option is off'
    pg.goto(BASE + '#/settings/player'); pg.wait_for_selector('#f-player-cast')
    assert not pg.is_checked('#f-player-cast')
    pg.check('#f-player-cast'); pg.click('[data-act=save-settings]'); time.sleep(.6)
    pg.goto(BASE + '#/movie/27205'); send('[data-act=cast]', 'Salon')
    wait_text(pg, '#cast-bar', 'Inception (2010)'); wait_text(pg, '#cast-state', 'Salon')
    pg.screenshot(path=shots + '29l-television.png')
    pg.click('#cast-toggle'); pg.wait_for_selector('#cast-toggle[data-order=resume]'); wait_text(pg, '#cast-state', 'En pause')
    slide('#cast-seek', 1200); slide('#cast-volume', 40); time.sleep(3)
    c = casting(); assert (c['state'], c['position'], c['volume']) == ('paused', 1200, 40), c
    wait_text(pg, '#cast-pos', '20:00')
    pg.goto(BASE + f'#/series/{sid}'); wait_text(pg, '#cast-bar', 'Inception')  # on every page
    pg.click('[data-act=season][data-n="2"]'); send('[data-act=ep-cast] >> nth=0', 'Chambre')  # an episode takes its place
    assert casting()['series'] == sid and casting()['device'] == 'Chambre', casting()
    pg.click('#cast-toggle'); pg.wait_for_selector('#cast-toggle[data-order=resume]')
    pg.click('[data-act=cast-stop]'); pg.wait_for_selector('#cast-toggle', state='detached')
    assert casting() is None and not pg.is_visible('#cast-bar')
    pg.goto(BASE + '#/settings/player'); pg.wait_for_selector('#f-player-cast'); pg.uncheck('#f-player-cast'); pg.click('[data-act=save-settings]'); time.sleep(.6)
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=open-folder]'); time.sleep(3.2)
    assert not pg.query_selector('[data-act=cast]'), 'television after the option was turned off'

    # ---- cross-seed, off by default: only its section of the settings
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=open-folder]')
    assert not pg.query_selector('[data-act=cs-search]') and not pg.query_selector('.cs-list'), 'cross-seed on the film page'
    pg.goto(BASE + '#/settings/client'); pg.wait_for_selector('#cs-card')
    assert not pg.is_checked('#cs-on') and not pg.query_selector('#cs-more [data-cs-indexer]'), 'cross-seed section not off'
    pg.click('#cs-on'); pg.wait_for_selector('#cs-more [data-cs-indexer]')
    assert not [x for x in pg.query_selector_all('#cs-more [data-cs-indexer]') if x.is_checked()], 'an indexer ticked by default'
    pg.screenshot(path=shots + '29g-cross-seed-settings.png')
    pg.click('#cs-on')
    assert not pg.query_selector('#cs-more [data-cs-indexer]')
    pg.goto(BASE + '#/settings/data'); pg.wait_for_selector('#version-card')
    with open(os.path.join(info['data'], 'settings.json')) as fh:
        assert 'crossSeed' not in fh.read(), 'cross-seed in the settings'
    for name in ('crossseeds.json', 'crossseed-reports.json'):
        assert not os.path.exists(os.path.join(info['data'], name)), name + ' written'
    pg.goto(BASE + '#/activity'); pg.wait_for_selector('[data-act=act-tab]')
    assert not pg.query_selector('[data-t="cross-seed"]'), 'cross-seed tab in Activity'

    # ---- a private tracker may refuse the integrated client: said only while both are chosen
    def cs_warned(): return 'client intégré' in pg.inner_text('#cs-warning')
    def cs_client(kind):
        pg.click('[data-act=dc-kind][data-kind=%s]' % kind); pg.wait_for_selector('[data-kind=%s].active' % kind)
        pg.wait_for_selector('#cs-more [data-cs-indexer]')
    def cs_tick(private):
        pg.evaluate('''(p) => { const e = document.querySelector('#cs-more [data-cs-indexer]'); e.dataset.private = p; if (e.checked) e.click(); e.click(); }''', private)
    pg.goto(BASE + '#/settings/client'); pg.wait_for_selector('#cs-card')
    pg.click('#cs-on'); pg.wait_for_selector('#cs-more [data-cs-indexer]')
    cs_client('qbittorrent'); cs_tick('1'); assert not cs_warned(), 'warning with another client'
    cs_client('builtin'); cs_tick('0'); assert not cs_warned(), 'warning for a public tracker'
    cs_tick('1'); assert cs_warned(), 'no warning for a private tracker'
    pg.evaluate("document.getElementById('toasts').replaceChildren()")
    pg.locator('#cs-card').screenshot(path=shots + '29g2-cross-seed-warning.png')
    pg.click('#cs-more [data-cs-indexer]'); assert not cs_warned(), 'warning without a tracker'
    pg.click('[data-act=cs-private]'); assert cs_warned(), 'no warning with the button'
    cs_client('qbittorrent'); assert not cs_warned(), 'warning after another client was chosen'
    pg.click('#nav a[href="#/discover"]'); pg.wait_for_selector('#unsaved'); pg.click('#unsaved [data-unsaved=discard]')

    # ---- cross-seed on: the button shows its result on the page and in Activity
    def cross_seed(on):
        pg.evaluate('''async (on) => { const s = await api('GET', '/settings');
          s.crossSeed = on ? { enabled: true, indexers: s.indexers.map((x) => x.id) } : undefined;
          await api('PUT', '/settings', s); state.settings = await api('GET', '/settings'); }''', on)
    cross_seed(True)
    pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('[data-act=cs-search]')
    pg.click('[data-act=cs-search]')
    pg.wait_for_selector('.cs-answer .cs-res', timeout=60000)
    pg.screenshot(path=shots + '29h-cross-seed-page.png')
    # a cross-seed refused by its tracker is not shown as seeding
    def refused(route):
        d = route.fetch().json()
        d['seeds'] = [{'hash': 'A' * 40, 'indexer': 'Privé <1>', 'name': 'x', 'state': 'tracker', 'error': 'tracker : <b>Client not allowed</b>'},
                      {'hash': 'B' * 40, 'indexer': 'Autre', 'name': 'x', 'state': 'seeding', 'ratio': 1.5}]
        route.fulfill(json=d)
    pg.route('**/api/crossseeds?*', refused)
    pg.evaluate("loadCrossSeeds('movie-27205', 'movie=27205', true)"); pg.wait_for_selector('.cs-list .tag.warn')
    assert 'Privé <1> · Erreur du tracker' in pg.inner_text('.cs-list .tag.warn'), pg.inner_text('.cs-list')
    assert 'Autre · Partage · ratio 1.50' in pg.inner_text('.cs-list'), pg.inner_text('.cs-list')
    assert 'tracker : <b>Client not allowed</b>' in pg.inner_text('.cs-list + .cs-res'), 'answer of the tracker'
    pg.evaluate("document.getElementById('toasts').replaceChildren()")
    pg.locator('#cs-movie-27205').screenshot(path=shots + '29h2-cross-seed-refused.png')
    pg.unroute('**/api/crossseeds?*')
    pg.click('.cs-answer a'); pg.wait_for_selector('[data-t="cross-seed"].active'); pg.wait_for_selector('#act .cs-res')
    assert 'Inception' in pg.inner_text('#act') and 'À la demande' in pg.inner_text('#act'), pg.inner_text('#act')
    wait_text(pg, '.cs-top', 'concernés')
    pg.screenshot(path=shots + '29i-cross-seed-activity.png')
    print('cross-seed:', pg.inner_text('#act').replace(chr(10), ' | ')[:400])
    cross_seed(False)

    # ---- list of the sites: each one is tested from its line, the list stays
    indexers = lambda: pg.evaluate("fetch('/api/indexers').then(r => r.json())")
    before, seen = indexers(), len(errors)
    row = lambda site: pg.locator(f'#def-list .def[data-id="{site}"]')
    result = lambda site: row(site).locator('.res').inner_text().strip()
    def wait_result(site, text):
        for _ in range(200):
            if result(site) == text:
                return
            time.sleep(.1)
        raise AssertionError(f'{site}: {result(site)!r}, not {text!r}')
    def open_list():
        pg.click('.page-head [data-act=add-indexer]'); pg.wait_for_selector('#def-list .def'); pg.wait_for_timeout(300)  # its animation
    sent = []
    note = lambda r: sent.append(r.post_data_json) if r.url.endswith('/api/indexers/test') else None
    pg.on('request', note)
    pg.goto(BASE + '#/indexers'); pg.wait_for_selector('#idx .item'); open_list()
    assert not pg.query_selector('[data-act=pick-torznab] button'), 'button of the generic Torznab'
    lines = pg.locator('#def-list [data-act=pick-def]').count()
    assert lines > 15 and pg.locator('#def-list [data-act=def-test]').count() == lines, lines
    # three in a row, without waiting
    for site in ('demotracker', 'offline', 'members'):
        row(site).locator('button').click()
    wait_result('demotracker', '✓ Site joignable'); wait_result('offline', 'Échec'); wait_result('members', 'Échec')
    why = lambda site: row(site).locator('.bad-text').get_attribute('title')
    assert '503' in why('offline') and 'Unknown account' in why('members'), (why('offline'), why('members'))
    assert not pg.query_selector('#toasts .toast'), pg.inner_text('#toasts')
    pg.screenshot(path=shots + '29h-indexer-list-tests.png')
    # the results survive the filters
    pg.fill('#def-q', 'offline'); assert pg.locator('#def-list .def').count() == 1 and result('offline') == 'Échec'
    pg.fill('#def-q', 'nothing like that'); pg.fill('#def-q', '')
    assert [result(x) for x in ('demotracker', 'offline', 'members', 'knaben')] == ['✓ Site joignable', 'Échec', 'Échec', ''], 'results lost by the filter'
    # with the keyboard; the line itself still opens the card, whose test
    # sends the same thing
    pg.fill('#def-q', 'members'); pg.focus('#def-lang'); pg.keyboard.press('Tab'); pg.keyboard.press('Enter')
    for _ in range(100):
        if len(sent) == 4: break
        time.sleep(.1)
    wait_result('members', 'Échec')
    assert len(sent) == 4 and pg.query_selector('#def-list'), (len(sent), 'the button opened the card')
    row('members').locator('.n').click(); pg.wait_for_selector('#cfg-name')
    pg.click('[data-test]'); pg.wait_for_selector('#cfg-result .bad-text')
    assert sent[-1] == sent[2] == sent[3] and sent[2]['settings'] == {'username': '', 'password': '', 'freeleech': 'true', 'sort': 'created'}, sent
    pg.click('.modal [data-close]')
    # three at a time; the list closed, those that wait are given up
    held, open_now, most = [], 0, 0
    def hold(r):
        global open_now, most
        open_now += 1; most = max(most, open_now); held.append(r)
    def free():
        global open_now
        while held:
            open_now -= 1; held.pop(0).fulfill(json={'results': 1})
    pg.route('**/api/indexers/test', hold)
    open_list()
    sites = pg.evaluate("[...document.querySelectorAll('#def-list [data-act=pick-def]')].slice(0, 8).map((x) => x.dataset.id)")
    for site in sites:
        row(site).locator('button').click(); row(site).locator('button').click()  # the second click does nothing
    pg.wait_for_timeout(500)
    assert len(held) == 3 and [result(x) for x in sites] == ['Test en cours…'] * 8, (len(held), [result(x) for x in sites])
    for _ in range(100):
        free(); pg.wait_for_timeout(50)
        if all(result(x) == '✓ Site joignable' for x in sites): break
    assert all(result(x) == '✓ Site joignable' for x in sites) and most == 3 and len(sent) == 5 + 8, (most, len(sent), [result(x) for x in sites])
    for site in sites[:5]:
        row(site).locator('button').click()
    pg.wait_for_timeout(300); assert len(held) == 3 and len(sent) == 16
    pg.keyboard.press('Escape'); pg.wait_for_timeout(500)
    for r in held:
        r.abort()
    assert not pg.query_selector('.modal') and len(sent) == 16, 'tests started after the list was closed'
    held.clear(); open_now = 0
    open_list(); assert result(sites[0]) == '', 'results kept after the window'
    # the list keeps its place
    last = pg.evaluate("(() => { const l = document.getElementById('def-list'); l.scrollTop = 1e6; return l.querySelector('.def:last-child').dataset.id; })()")
    place = lambda: pg.evaluate("document.getElementById('def-list').scrollTop")
    top = place(); row(last).locator('button').click(); wait_result(last, 'Test en cours…')
    pg.wait_for_timeout(300); free(); wait_result(last, '✓ Site joignable'); assert top > 0 and place() == top, (top, place())
    pg.unroute('**/api/indexers/test')
    pg.click('.modal [data-close]')
    # readable in a narrow window
    pg.set_viewport_size({'width': 600, 'height': 800})
    for lang, ok, ko in (('fr', '✓ Site joignable', 'Échec'), ('de', None, None)):
        pg.evaluate(f"setLanguage('{lang}')"); pg.evaluate('addIndexerModal()'); pg.wait_for_selector('#def-list .def')
        for site in ('demotracker', 'members'):
            row(site).locator('button').click(); row(site).locator('.ok-text, .bad-text').wait_for()
        assert ok is None or (result('demotracker'), result('members')) == (ok, ko)
        row('members').scroll_into_view_if_needed()
        pg.screenshot(path=shots + f'29i-indexer-list-600-{lang}.png')
        out = pg.evaluate("""() => { const list = document.getElementById('def-list'), box = list.getBoundingClientRect(); const bad = [];
          for (const r of list.querySelectorAll('.def')) { const parts = [...r.children].filter((x) => x.offsetWidth).map((x) => x.getBoundingClientRect());
            if (parts.some((p) => p.left < box.left || p.right > box.right) || parts.some((p, i) => parts.some((q, j) => j > i && p.left < q.right - 1 && q.left < p.right - 1 && p.top < q.bottom - 1 && q.top < p.bottom - 1))) bad.push(r.innerText); }
          return [bad, list.scrollWidth > list.clientWidth]; }""")
        assert out == [[], False], (lang, out)
        pg.click('.modal [data-close]')
    pg.evaluate("setLanguage('fr')"); pg.set_viewport_size({'width': 1440, 'height': 900})
    pg.remove_listener('request', note)
    assert indexers() == before, 'an indexer was added by a test'

    # ---- the list of the indexers in a file: saved, then read again, changed
    configured = lambda: pg.evaluate("api('GET', '/settings').then((s) => s.indexers)")
    mine, file = configured(), '/tmp/cinearr-indexers.json'
    pg.click('[data-act=idx-export]'); pg.wait_for_selector('.modal [data-yes]')
    assert 'en clair' in pg.inner_text('.modal .body')
    pg.screenshot(path=shots + '29j-indexers-export.png')
    with pg.expect_download() as d:
        pg.click('.modal [data-yes]')
    pg.wait_for_selector('.modal', state='detached')
    assert re.fullmatch(r'indexers-\d{4}-\d\d-\d\d\.json', d.value.suggested_filename), d.value.suggested_filename
    d.value.save_as(file); saved = json.load(open(file))
    assert saved['format'] == 'indexer-list' and [(x['name'], x['definitionId']) for x in saved['indexers']] == [(x['name'], x.get('definitionId', '')) for x in mine], saved
    demo = next(x for x in saved['indexers'] if x['definitionId'] == 'demotracker')
    account = {'kind': 'cardigann', 'definitionId': 'members', 'name': 'Members', 'settings': {'username': 'jean', 'password': 'the password'}}
    changed = {**saved, 'indexers': [{**demo, 'name': 'Demo <b>', 'priority': 3}, account, {'kind': 'newznab', 'name': 'Usenet'}, {'kind': 'torznab', 'name': 'Files', 'baseUrl': 'ftp://127.0.0.1/'}]}
    def read_file(content, then='.modal h3'):
        open(file, 'w').write(content if isinstance(content, str) else json.dumps(content))
        with pg.expect_file_chooser() as c:
            pg.click('[data-act=idx-import]')
        c.value.set_files(file); pg.wait_for_selector(then)
        return pg.inner_text('.modal .body')
    def run_import():
        pg.click('.modal [data-yes]'); pg.wait_for_selector('.modal [data-yes]', state='detached')
        text = pg.inner_text('.modal .body'); pg.click('.modal [data-no]'); assert not pg.query_selector('.modal')
        return text
    text = read_file(changed)
    assert all(x in text for x in ('Nouveaux 1', 'Members', 'Déjà configurés 1', 'Demo <b>', 'Non pris en charge 2', 'Type d’indexeur inconnu : newznab', 'Usenet', 'Adresse non valide', 'Files')) and 'password' not in text, text
    pg.screenshot(path=shots + '29k-indexers-import.png')
    pg.click('.modal [data-no]'); assert configured() == mine, 'changed before the user agreed'
    # mine are kept, then replaced: each keeps its id
    read_file(changed); assert pg.is_checked('[name=idx-present][value=replace]'); pg.check('[value=keep]')
    text = run_import()
    assert all(x in text for x in ('ajoutés : 1', 'remplacés : 0', 'ignorés : 3', 'Déjà configurés')), text
    now = configured(); added_id = now[-1]['id']
    assert now[:-1] == mine and now[-1]['settings'] == account['settings'] and now[-1]['enabled'] and now[-1]['priority'] == 25, now
    pg.wait_for_selector(f'#idx [data-id="{added_id}"]')
    assert 'Déjà configurés 2' in read_file(changed); text = run_import()
    assert all(x in text for x in ('ajoutés : 0', 'remplacés : 2', 'ignorés : 2')), text
    now = {x['id']: x['name'] for x in configured()}; demo_id = next(x['id'] for x in mine if x.get('definitionId') == 'demotracker')
    assert now == {**{x['id']: x['name'] for x in mine}, demo_id: 'Demo <b>', added_id: 'Members'}, now
    wait_text(pg, '#idx', 'Demo <b>')
    # files that hold no list, or that are damaged or too recent: a message, nothing changed
    now = configured()
    for content, why in (('{"a": 1}', 'n’est pas une liste'), (json.dumps(saved)[:-30], 'endommagé'), ({**saved, 'version': 2}, 'plus récente'), ('x' * (1 << 20) + 'x', 'trop gros'), ({**saved, 'indexers': []}, 'aucun indexeur')):
        text = read_file(content, '.modal .bad-text'); assert why in text and not pg.query_selector('.modal [data-yes]'), text
        pg.click('.modal [data-no]')
    text = read_file({**saved, 'indexers': [{'kind': 'other', 'name': 'X'}]}); assert pg.is_disabled('.modal [data-yes]'), text
    pg.click('.modal [data-no]'); assert configured() == now
    # the first file gives back what there was
    read_file(saved); run_import(); pg.evaluate("(id) => api('DELETE', '/indexers/' + id)", added_id)
    assert indexers() == before, indexers()
    os.remove(file)
    # the refused tests are answers of the API, and the only errors
    new = errors[seen:]; del errors[seen:]
    assert all('400 (Bad Request)' in e for e in new), new

    # ---- manual search: the figures of the sites, the private indexers and the
    # discarded results (other titles, unreadable names), while the sites answer
    def sites(**kw):  # the fake sites of tools/e2e: late=off holds the late one, right=off leaves out the title
        urllib.request.urlopen(info['tracker'] + '/other/set?' + '&'.join(f'{k}={v}' for k, v in kw.items())).read()
    kept, added = indexers(), {}
    add_site = lambda s: added.update({s: pg.evaluate("(i) => api('POST', '/indexers', i)", {'definitionId': s, 'kind': 'cardigann', 'name': {'wide': 'Wide Site', 'club': 'Club', 'late': 'Late Site', 'offline': 'Offline Site'}[s], 'enabled': True, 'priority': 25})['id']})
    remove = lambda i: pg.evaluate("(id) => api('DELETE', '/indexers/' + id)", i)
    for s in ('wide', 'club', 'late', 'offline'):
        add_site(s)
    figures = lambda: dict(x.split(' : ') for x in pg.locator('.dt-head .tag').all_inner_texts())
    names = lambda: [x.strip() for x in pg.locator('.dt-body .rel-title').all_inner_texts()]
    box = lambda what: pg.locator(f'.dt-head [data-act=search-{what}]')
    number = lambda what: pg.inner_text(f'.dt-head [data-act=search-{what}] ~ .muted').strip('()')
    def until(ok, why):
        for _ in range(200):
            if ok(): return
            pg.wait_for_timeout(50)
        raise AssertionError(f'{why}: {figures()} {names()}')
    def done():
        pg.wait_for_selector('.modal [data-done="1"]', state='attached', timeout=60000)
    away = lambda: pg.mouse.move(5, 5)
    def open_film():
        pg.goto(BASE + '#/movie/27205'); pg.wait_for_selector('.hero [data-act=manual]')
        pg.click('.hero [data-act=manual]'); away(); pg.wait_for_selector('.modal')
    sites(late='off')
    open_film(); until(lambda: len(figures()) == 4, 'three sites and an error')
    assert figures() == {'Demo Tracker': '6', 'Wide Site': '2', 'Club · privé': '1', 'Offline Site': 'erreur'}, figures()
    found = names()
    assert len(found) == 8 and all(n.startswith('Inception.2010') and 'CLUB' not in n for n in found), found
    assert not box('discarded').is_checked() and (number('discarded'), number('private')) == ('8', '1 résultat'), (number('discarded'), number('private'))
    pg.screenshot(path=shots + '14b-manual-search-figures.png')
    # ticked: after all the others, refused with the reason, and counted
    box('discarded').click(); rows = names()
    assert rows[:8] == found and len(rows) == 8 + 6 and not any(n.startswith('Inception.2010') for n in rows[8:]), rows
    assert figures() == {'Demo Tracker': '7', 'Wide Site': '7', 'Club · privé': '3', 'Offline Site': 'erreur'} and number('private') == '3 résultats', figures()
    line = lambda name: pg.locator('.dt-body tbody tr', has=pg.locator('.rel-title', has_text=name))
    for name, why in (('Tenet.2020', 'Le titre ne correspond pas au film (Tenet 2020)'), ('Inception MULTi DVDRip', 'Titre de release illisible')):
        r = line(name)
        assert 'rejected' in r.get_attribute('class') and why in r.locator('.why').first.inner_text() and 'Télécharger quand même' in r.locator('button').inner_text(), (name, r.inner_text())
    pg.locator('.dt-body .scroll').evaluate('(x) => { x.scrollTop = x.scrollHeight; }')
    # the names of the columns stay above the refused rows that scroll
    assert pg.evaluate("(() => { const r = document.querySelector('.dt-body th').getBoundingClientRect(); return document.elementFromPoint(r.left + 20, r.top + r.height / 2).tagName; })()") == 'TH'
    pg.screenshot(path=shots + '14c-manual-search-discarded.png')
    # with the keyboard, the box keeps the focus; the private indexers add theirs
    pg.keyboard.press('Space'); assert names() == found and not box('discarded').is_checked(), names()
    pg.keyboard.press('Space'); assert names() == rows, names()
    box('private').click(); both = names()
    assert len(both) == 9 + 8 and all(n.startswith('Inception.2010') for n in both[:9]) and sum('CLUB' in n for n in both) == 3, both
    box('discarded').click(); assert len(names()) == 9 and figures()['Club · privé'] == '1', (names(), figures())
    box('private').click(); assert names() == found, names()
    # a site answers while the pointer is on the list: the rows stay where they
    # are, box ticked or not, and the new ones come when it leaves
    for ticked in (True, False):
        if not ticked:
            pg.keyboard.press('Escape'); sites(late='off'); open_film(); until(lambda: len(figures()) == 4, 'opened again')
            assert not box('discarded').is_checked() and names() == found, 'box kept from the last search'
        if ticked:
            box('discarded').click()
        shown = names(); r = pg.locator('.dt-body tbody tr').nth(3); r.hover()
        place = r.bounding_box()['y']; pg.wait_for_timeout(200)
        sites(late='on'); done(); pg.wait_for_timeout(200)
        assert names() == shown and abs(r.bounding_box()['y'] - place) < 1, (ticked, place, r.bounding_box(), names())
        assert figures()['Late Site'] == ('2' if ticked else '1') and number('discarded') == '9', (figures(), number('discarded'))
        away(); until(lambda: len(names()) == len(shown) + (2 if ticked else 1), 'the new results')
        rows = names(); n = 9 if ticked else len(rows)
        assert all(x.startswith('Inception.2010') for x in rows[:n]) and not any(x.startswith('Inception.2010') for x in rows[n:]), rows
        if ticked:  # ticked then unticked while the site searches
            box('discarded').click(); assert len(names()) == 9, names()
    # results that wait although the pointer is not on the list come when it moves
    if not pg.query_selector('.modal'):
        open_film(); done()
    away(); pg.evaluate("currentSearch.held = true; drawSearchHead(currentSearch)"); pg.wait_for_selector('.dt-held')
    pg.mouse.move(8, 8); assert not pg.query_selector('.dt-held'), pg.inner_text('.dt-head')
    # the button of a row sends the release of that row
    sent = []
    def take(r):
        sent.append(r.request.post_data_json); r.fulfill(json=None)
    pg.route('**/grab', take)
    for name in ('Inception MULTi DVDRip', 'Dunkirk.2017', 'Inception.2010.1080p.WEB-DL.x264-WIDE'):
        if not pg.query_selector('.modal'):
            open_film(); done()
        box('discarded').click(); line(name).locator('button').click(); pg.wait_for_selector('.modal', state='detached')
        assert sent[-1]['title'].startswith(name), (name, sent[-1])
    # an episode and a season
    for season, good, left in ((False, 'S02E01', 6), (True, 'S02', 6)):
        pg.goto(BASE + '#/series/1920'); pg.wait_for_selector('[data-act=season][data-n="2"]'); pg.click('[data-act=season][data-n="2"]')
        pg.click('[data-act=season-manual]' if season else '[data-act=ep-manual][data-season="2"][data-episode="1"]'); away(); done()
        found = names(); before_tick = figures()
        assert (before_tick['Wide Site'], before_tick['Club · privé'], before_tick['Late Site']) == ('2', '1', '1') and all('Twin.Peaks.S02' in n for n in found), (before_tick, found)
        assert len(found) == int(before_tick['Demo Tracker']) + 3 and number('discarded') == '7', (found, number('discarded'))
        box('discarded').click(); rows = names()
        assert rows[:len(found)] == found and len(rows) == len(found) + left and (figures()['Wide Site'], figures()['Club · privé'], figures()['Late Site']) == ('7', '2', '2'), (rows, figures())
        assert 'Le titre ne correspond pas à la série (Fargo)' in line('Fargo.S02E01.1080p').locator('.why').first.inner_text()
        assert 'Ce n’est pas une release d’épisode ou de saison' in line('Twin Peaks - Episode 8 VOSTFR').locator('.why').first.inner_text()
        if season:
            pg.screenshot(path=shots + '26e-season-discarded.png')
        line('Twin Peaks - Episode 8 VOSTFR').locator('button').click(); pg.wait_for_selector('.modal', state='detached')
        assert sent[-1]['release']['title'] == 'Twin Peaks - Episode 8 VOSTFR' and len(sent[-1]['episodes']) == (22 if season else 1), sent[-1]
    pg.unroute('**/grab')
    # the notes of the tags, for a film and for a season, in every language
    def open_season():
        pg.goto(BASE + '#/series/1920'); pg.wait_for_selector('[data-act=season][data-n="2"]'); pg.click('[data-act=season][data-n="2"]')
        pg.click('[data-act=season-manual]'); away(); pg.wait_for_selector('.modal')
    for lang in ('en', 'es', 'it', 'de', 'pt', 'pt-br', 'fr'):
        pg.evaluate(f"setLanguage('{lang}')")
        want = ['Uploader: group that made this release', 'Download not counted by the site: your ratio does not drop']
        if lang != 'en':
            words = json.load(open(f'internal/i18n/locales/{lang}.json')); want = [words[k] for k in want]
        for search in (open_film, open_season):
            search(); done(); box('private').click()
            tags = pg.evaluate("(x) => [...x.querySelectorAll('.tag')].filter((e) => ['CLUB', 'freeleech'].includes(e.textContent)).map((e) => e.title)", line('-CLUB').first.element_handle())
            assert tags == want, (lang, search.__name__, tags)
            pg.keyboard.press('Escape')
    # nothing kept: the message, with the box; only private results; nothing discarded
    for i in kept: remove(i['id'])
    sites(right='off'); open_film(); done()
    empty = lambda: pg.inner_text('.dt-body')
    assert 'Vos sites n’ont renvoyé que des versions d’autres titres' in empty() and number('discarded') == '8' and figures()['Wide Site'] == '0', (empty(), figures())
    pg.screenshot(path=shots + '14d-manual-search-only-discarded.png')
    box('discarded').click(); assert len(names()) == 6 and figures()['Wide Site'] == '5', (names(), figures())
    box('discarded').click(); assert 'Vos sites n’ont renvoyé que des versions d’autres titres' in empty(), empty()
    pg.keyboard.press('Escape')
    for s in ('wide', 'late', 'offline'): remove(added.pop(s))
    open_film(); done(); assert 'Vos sites n’ont renvoyé que des versions d’autres titres' in empty(), empty()
    box('discarded').click(); assert 'cochez « Indexeurs privés »' in empty() and number('private') == '2 résultats', empty()
    box('private').click(); assert len(names()) == 2, names()
    pg.keyboard.press('Escape'); remove(added.pop('club'))
    for i in kept: pg.evaluate("(i) => api('POST', '/indexers', i)", i)
    pg.goto(BASE + '#/series/1920'); pg.wait_for_selector('[data-act=season][data-n="2"]'); pg.click('[data-act=season][data-n="2"]')
    pg.click('[data-act=season-manual]'); away(); done()
    assert names() and box('discarded').count() == 0 and box('private').count() == 0, names()
    pg.keyboard.press('Escape')
    # readable in a narrow window
    for s in ('wide', 'club', 'late', 'offline'): add_site(s)
    sites(); pg.set_viewport_size({'width': 600, 'height': 800})
    for lang in ('fr', 'de'):
        pg.evaluate(f"setLanguage('{lang}')"); open_film(); done()
        for what in ('discarded', 'private'): box(what).click()
        assert len(names()) == 19, names()
        pg.screenshot(path=shots + f'14e-manual-search-600-{lang}.png')
        out = pg.evaluate("""() => { const m = document.querySelector('.modal').getBoundingClientRect(), parts = [...document.querySelectorAll('.dt-head .row > *')].filter((x) => x.offsetWidth && x.className !== 'spacer').map((x) => [x.innerText, x.getBoundingClientRect()]);
          const over = parts.filter(([, p], i) => p.left < m.left || p.right > m.right || parts.some(([, q], j) => j > i && p.left < q.right - 1 && q.left < p.right - 1 && p.top < q.bottom - 1 && q.top < p.bottom - 1)).map(([t]) => t);
          return [m.left >= 0 && m.right <= innerWidth, over]; }""")
        assert out == [True, []], (lang, out)
        pg.keyboard.press('Escape')
    pg.evaluate("setLanguage('fr')"); pg.set_viewport_size({'width': 1440, 'height': 900})
    for i in added.values(): remove(i)

    # ---- reset empties the library lists, never the files
    files_before = [os.path.join(d, f) for d, _, fs in os.walk(info['library']) for f in fs]
    assert files_before, 'no film file before the reset'
    pg.goto(BASE + '#/settings/data'); pg.wait_for_selector('[data-act=reset-app]')
    pg.screenshot(path=shots + '29-settings-data.png')
    pg.click('[data-act=reset-app]'); pg.wait_for_selector('#reset-players')
    assert not pg.query_selector('#reset-lib')
    pg.screenshot(path=shots + '30-reset-dialog.png')
    pg.click('.modal [data-yes]')
    pg.wait_for_selector('.setup')
    wait_text(pg, '.setup', 'Welcome to Cinearr')
    lib = pg.evaluate("fetch('/api/movies').then(r => r.json())")
    ser = pg.evaluate("fetch('/api/series').then(r => r.json())")
    assert len(lib) == 0 and len(ser) == 0, (len(lib), len(ser))
    assert all(os.path.exists(f) for f in files_before), 'a file was touched by the reset'
    scan = pg.evaluate("fetch('/api/library/scan').then(r => r.json())")
    assert not scan.get('finished') or scan['finished'].startswith('0001'), scan  # old report forgotten
    pg.screenshot(path=shots + '31-after-reset.png')
    # the wizard again, with the same folders: when it ends, the folders are
    # read and the library is filled from the files on disk
    for _ in range(3):  # welcome, client, library
        if pg.query_selector('#f-libraryPath'):
            break
        pg.click('[data-act=w-next]'); time.sleep(0.4)
    pg.fill('#f-libraryPath', info['library']); pg.fill('#f-seriesPath', info['series'])
    while pg.query_selector('[data-act=w-next]'):
        pg.click('[data-act=w-next]'); time.sleep(0.4)
        if pg.query_selector('.pcard[data-id=vlc]') and not pg.query_selector('.pcard[data-id=vlc].active'):
            pg.click('.pcard[data-id=vlc]'); pg.wait_for_selector('#player-res .ok-text')
    for _ in range(100):
        lib = pg.evaluate("fetch('/api/movies').then(r => r.json())")
        if lib:
            break
        time.sleep(0.2)
    assert [m['title'] for m in lib] == ['Inception'], [m['title'] for m in lib]
    pg.goto(BASE + '#/library'); time.sleep(1)
    assert 'filmtest' not in pg.inner_text('#view')
    pg.screenshot(path=shots + '32-library-after-new-setup.png')
    b.close()
bad = [e for e in errors if 'image.tmdb.org' not in e and 'ERR_' not in e]
assert not bad, f'console errors: {bad}'
print('player args:', open(ARGS).read().split('\n') if os.path.exists(ARGS) else None)
print('INTERFACE OK')
