#!/bin/sh
# away.sh: Away.hgo, with the database away for two seconds in the middle. DATABASE_URL is any Postgres.
cd "$(dirname "$0")/.." || exit 1
exec python3 - <<'P'
import os, socket, subprocess, sys, tempfile, threading, time, urllib.parse

url = urllib.parse.urlsplit(os.environ["DATABASE_URL"])
pairs, away = [], False
door = socket.create_server(("127.0.0.1", 0))


def copy(a, b):
    try:
        while data := a.recv(65536):
            b.sendall(data)
    except OSError:
        pass
    for s in (a, b):
        try:
            s.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass


def welcome():
    while True:
        a, _ = door.accept()
        if away:
            a.close()
            continue
        b = socket.create_connection((url.hostname, url.port or 5432))
        pairs.append((a, b))
        for x, y in ((a, b), (b, a)):
            threading.Thread(target=copy, args=(x, y), daemon=True).start()


threading.Thread(target=welcome, daemon=True).start()
through = url._replace(netloc="%s@127.0.0.1:%d" % (url.netloc.rsplit("@", 1)[0], door.getsockname()[1])).geturl()
out = tempfile.mkdtemp()
subprocess.run(["hago", "build", "tries/Away.hgo", "-i", ".", "-o", out + "/away"], check=True)
program = subprocess.Popen([out + "/away"], env={**os.environ, "DATABASE_URL": through})
time.sleep(2)
away = True
for a, b in pairs:
    for s in (a, b):
        try:
            s.shutdown(socket.SHUT_RDWR)
        except OSError:
            pass
time.sleep(2)
away = False
sys.exit(program.wait())
P
