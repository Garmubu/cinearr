# Server mode: starts the real cinearr with CINEARR_SERVER=1 and drives the
# login page, the forced change of the default password, the account card
# of the settings and the sign-out with Playwright. Run through run.sh.
import json, os, shutil, subprocess, sys, time, urllib.request
from playwright.sync_api import sync_playwright

BASE = 'http://127.0.0.1:7981/'
DATA = '/tmp/cinearr-server-e2e'
shutil.rmtree(DATA, ignore_errors=True)
os.makedirs(DATA + '/films')
with open(DATA + '/films/Le Film (2001).mkv', 'wb') as f:
    f.write(b'video')
with open(DATA + '/library.json', 'w') as f:
    json.dump([{'tmdbId': 7, 'title': 'Le Film', 'year': 2001, 'status': 'available', 'added': '2026-01-01T00:00:00Z',
                'file': {'path': DATA + '/films/Le Film (2001).mkv', 'size': 5, 'qualityName': 'Bluray-1080p'}}], f)
env = dict(os.environ, CINEARR_SERVER='1')
proc = subprocess.Popen(['bin/cinearr-e2e', '-listen', '127.0.0.1:7981', '-data', DATA],
                        env=env, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
errors = []


def health():
    with urllib.request.urlopen(BASE + 'api/health', timeout=2) as r:
        return json.load(r)


try:
    for _ in range(100):
        try:
            if health().get('status') == 'ok':
                break
        except OSError:
            time.sleep(0.1)
    else:
        raise AssertionError('cinearr did not start')
    # without a session the API answers 401
    try:
        urllib.request.urlopen(BASE + 'api/status', timeout=2)
        raise AssertionError('status without a session')
    except urllib.error.HTTPError as e:
        assert e.code == 401, e.code

    with sync_playwright() as p:
        b = p.chromium.launch()
        pg = b.new_page(viewport={'width': 1280, 'height': 800}, locale='fr-FR')
        pg.on('console', lambda m: errors.append(m.text) if m.type == 'error' and '401' not in m.text and '403' not in m.text else None)
        pg.on('pageerror', lambda e: errors.append(str(e)))
        pg.goto(BASE)
        pg.wait_for_selector('#login-form')
        assert pg.url == BASE + 'login', pg.url
        text = pg.inner_text('#login')
        assert 'Première connexion' in text and 'admin' in text, text  # French from the browser
        pg.fill('#l-user', 'admin')
        pg.fill('#l-pass', 'wrong')
        pg.click('button[type=submit]')
        pg.wait_for_selector('#login-error:not([hidden])')
        assert 'incorrect' in pg.inner_text('#login-error')
        pg.fill('#l-pass', 'admin')
        pg.click('button[type=submit]')
        pg.wait_for_selector('#change-form')
        # the interface stays closed until the password is changed
        assert pg.evaluate("fetch('/api/status').then(r => r.status)") == 403
        pg.fill('#c-pass', 'serveur-e2e')
        pg.fill('#c-confirm', 'autre-chose')
        pg.click('button[type=submit]')
        pg.wait_for_selector('#login-error:not([hidden])')
        # a password equal to the user name is refused by the server
        pg.fill('#c-user', 'jean-dupont')
        pg.fill('#c-pass', 'jean-dupont')
        pg.fill('#c-confirm', 'jean-dupont')
        pg.click('button[type=submit]')
        for _ in range(50):
            if 'autre mot de passe' in pg.inner_text('#login-error'):
                break
            time.sleep(0.1)
        else:
            raise AssertionError(pg.inner_text('#login-error'))
        errors[:] = [e for e in errors if 'status of 400' not in e]  # the refusal itself
        pg.fill('#c-user', 'jean')
        pg.fill('#c-pass', 'serveur-e2e')
        pg.fill('#c-confirm', 'serveur-e2e')
        pg.click('button[type=submit]')
        pg.wait_for_url(BASE)
        pg.wait_for_selector('#side-status a[data-act=logout]')
        st = pg.evaluate("api('GET', '/status')")
        assert st['serverMode'] and not st['canPlay'] and not st['canInstallPlayers'] and not st['mustChangePassword'], st
        # no player step in the setup wizard
        assert not pg.evaluate("SETUP_STEPS().includes('player')")
        # the settings: the account card, no player, no folder dialog
        pg.evaluate("api('GET', '/settings').then(s => api('PUT', '/settings', {...s, setupDone: true, uiLanguage: 'fr'}))")
        pg.goto(BASE + '#/discover')
        pg.reload()
        pg.goto(BASE + '#/settings/general')
        pg.wait_for_selector('#access-card [data-act=change-password]')
        assert pg.input_value('#acc-user') == 'jean'
        pg.click('[data-act=set-tab][data-tab=player]')  # the televisions only
        pg.wait_for_selector('#f-player-cast')
        assert not pg.query_selector('#player-box') and not pg.query_selector('#pl-watched')
        pg.click('[data-act=set-tab][data-tab=general]')
        pg.wait_for_selector('#access-card [data-act=api-key-new]')
        pg.click('[data-act=api-key-new]')
        pg.wait_for_selector('#access-card input.mono')
        key = pg.input_value('#access-card input.mono')
        req = urllib.request.Request(BASE + 'api/status', headers={'X-Api-Key': key})
        with urllib.request.urlopen(req, timeout=2) as r:
            assert r.status == 200
        pg.click('[data-act=set-tab][data-tab=library]')
        pg.wait_for_selector('[data-act=pick]', state='attached')
        assert not pg.is_visible('[data-act=pick]')
        # a film marked as watched by hand, then shown so in the library
        # (this server has no TMDB key: the cast is not asked)
        pg.route('**/api/tmdb/7', lambda r: r.fulfill(status=200, content_type='application/json', body='{}'))
        pg.goto(BASE + '#/movie/7')
        pg.wait_for_selector('[data-act=watched]')
        assert 'Marquer comme vu' in pg.inner_text('[data-act=watched]')
        pg.click('[data-act=watched]')
        pg.wait_for_selector('.meta .ok-text')
        assert 'Marquer comme non vu' in pg.inner_text('[data-act=watched]')
        pg.goto(BASE + '#/library/films')
        pg.wait_for_selector('.poster .seen')
        assert os.path.exists(DATA + '/films/Le Film (2001).mkv')
        # the indexers come from a file and go to another one
        feed = {'kind': 'torznab', 'definitionId': '', 'name': 'Flux', 'enabled': True, 'priority': 25, 'baseUrl': 'http://127.0.0.1:9/', 'apiKey': 'the key', 'private': True, 'noProxy': False, 'settings': {}}
        with open(DATA + '/list.json', 'w') as f:
            json.dump({'format': 'indexer-list', 'version': 1, 'indexers': [feed]}, f)
        pg.goto(BASE + '#/indexers')
        pg.wait_for_selector('#idx .empty')
        assert pg.is_disabled('[data-act=idx-export]')
        with pg.expect_file_chooser() as c:
            pg.click('[data-act=idx-import]')
        c.value.set_files(DATA + '/list.json')
        pg.click('.modal [data-yes]:enabled')
        pg.wait_for_selector('#idx .item')
        assert 'ajoutés : 1' in pg.inner_text('.modal .body')
        pg.click('.modal [data-no]')
        pg.click('[data-act=idx-export]')
        with pg.expect_download() as d:
            pg.click('.modal [data-yes]')
        d.value.save_as(DATA + '/list.json')
        assert json.load(open(DATA + '/list.json'))['indexers'] == [feed]
        # sign out, then in again with the new password
        pg.click('#side-status a[data-act=logout]')
        pg.wait_for_selector('#login-form')
        assert 'Première connexion' not in pg.inner_text('#login')
        pg.fill('#l-user', 'jean')
        pg.fill('#l-pass', 'serveur-e2e')
        pg.check('#l-remember')
        pg.click('button[type=submit]')
        pg.wait_for_url(BASE)
        cookie = [c for c in pg.context.cookies() if c['name'] == 'cinearr_session'][0]
        assert cookie['httpOnly'] and cookie['sameSite'] == 'Strict' and cookie['expires'] > time.time() + 29 * 86400, cookie
        b.close()
    if errors:
        print('console errors:', errors)
        sys.exit(1)
    print('SERVER MODE OK')
finally:
    proc.terminate()
    proc.wait(timeout=10)
