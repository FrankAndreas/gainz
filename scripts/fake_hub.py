"""A stand-in for the family hub: the logins and people the tracker's backend asks it for, over HTTP.
scripts/test-nas-update.sh runs it next to the backends. Standard library only; all people are invented.

    python fake_hub.py 0.0.0.0:8086

A token is tok-<person>, e.g. tok-anna.
"""

import http.server
import json
import sys

PEOPLE = {
    "anna": {"id": 1, "name": "Anna Muster", "theme": "light"},
    "bea": {"id": 3, "name": "Bea Beispiel", "theme": "aurora"},
}


class Handler(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, status, data):
        body = json.dumps(data).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        scheme, _, token = self.headers.get("Authorization", "").partition(" ")
        caller = PEOPLE.get(token.removeprefix("tok-")) if scheme == "Bearer" and token.startswith("tok-") else None

        def shown(p):
            return {**p, "role": "PARENT", "color": None, "language": "de"}

        if self.path == "/api/session?app=fitness":
            if caller is None:
                return self.send(200, {"valid": False, "person": None})
            return self.send(200, {"valid": True, "person": shown(caller), "renew": False, "access": True})
        if self.path == "/api/apps/fitness/people":
            if caller is None:
                return self.send(401, {})
            return self.send(200, [shown(p) for p in PEOPLE.values()])
        return self.send(404, {})


if __name__ == "__main__":
    host, port = sys.argv[1].rsplit(":", 1)
    http.server.ThreadingHTTPServer((host, int(port)), Handler).serve_forever()
