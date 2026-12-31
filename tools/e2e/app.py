# The harness (bin/e2e, built by run.sh), started by a script with a TMDB of its own.
import json, subprocess, time, urllib.request

BASE = 'http://127.0.0.1:7980/'


class App:
    def __init__(self, *args):
        self.p = subprocess.Popen(['bin/e2e', *args], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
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

    def tmdb(self, path):
        """Asks the fake TMDB itself."""
        return urllib.request.urlopen(self.info['tmdb'] + path).read()

    def settings(self, **kw):
        s = self.api('GET', '/settings'); s.update(kw); self.api('PUT', '/settings', s)

    def stop(self):
        self.p.terminate(); self.p.wait()
