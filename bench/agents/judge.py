#!/usr/bin/env python3
"""The judge of the box office: says which behaviours of SPEC-1.md, and of SPEC-2.md on top of it, a program has.

    python3 judge.py 1 DIR
    python3 judge.py 2 DIR [--before DIR1]

DIR has the program, with its ./run. DIR1 has the one of session 1, whose database DIR takes over: without it, that is not tried.
The judge knows the program by HTTP alone. It plays the payments and the mails itself, and has a new database for each stage.

Its parts, in order: the plays of the services, the programs, what a stage has (the requests, what it remembers of them, the audit at
its end), the stages, and the running of the stages at the same time, each in its own process.
"""

import argparse
import contextlib
import datetime
import hashlib
import http.client
import http.server
import json
import multiprocessing
import os
import random
import shutil
import signal
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
import traceback
import urllib.parse
from concurrent.futures import ThreadPoolExecutor

POSTGRES = ["podman", "exec", "lif-bench-pg", "psql", "-U", "postgres", "-v", "ON_ERROR_STOP=1", "-qAtc"]
POSTGRES_AT = ("127.0.0.1", 55440)
DATABASE = "postgres://postgres:bench@127.0.0.1:55440/%s?sslmode=disable"

# What the specification bounds, in seconds, and what a loaded machine may add to it.
ANSWER, ANSWER_MARGIN = 5.0, 1.0
SOON, SOON_MARGIN = 2.0, 1.0  # to expire, and to take the seats that are free
RETRY, RETRY_MARGIN = 5.0, 1.5
LISTEN, LISTEN_MARGIN = 10.0, 3.0
# What it does not bound: how long things may take to settle once the services work well.
SETTLE = 45.0
SETTLE_KILLED = 75.0  # and after a program was killed, which may have left something taken
STAGE_MOST = 400  # for a whole stage, which takes a minute if the program is well

CODES = {"bad_json": 400, "missing_key": 400, "not_found": 404, "sold_out": 409, "wrong_state": 409, "invalid": 422, "key_reused": 422}
STATES = ["held", "paying", "paid", "declined", "cancelled", "expired", "refunding", "refunded"]
HOLDS = {"held", "paying"}
SOLD = {"paid", "refunding"}


class Fault(Exception):
    """Something that the specification says, and is not so."""


class Gone(Exception):
    """There was no answer."""


def short(x, n=300):
    text = x if isinstance(x, str) else json.dumps(x, ensure_ascii=False, default=str)
    return text if len(text) <= n else text[:n] + "..."


def psql(sql):
    for i in range(5):
        done = subprocess.run(POSTGRES + [sql], capture_output=True, text=True, stdin=subprocess.DEVNULL)
        if done.returncode == 0:
            return done.stdout
        time.sleep(0.5 * (i + 1))
    raise RuntimeError("psql: " + done.stderr.strip())


_ports = []  # the sockets that keep a port ours, among all the judges of the machine


def free_port():
    """A port that nobody has, under those that the system gives to clients."""
    while True:
        port = random.SystemRandom().randrange(20000, 32000)
        mark = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        try:
            mark.bind("\0boxoffice-judge-%d" % port)
            with socket.socket() as probe:
                probe.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                probe.bind(("127.0.0.1", port))
        except OSError:
            mark.close()
            continue
        _ports.append(mark)
        return port


# --------------------------------------------------------------------------------------------------------------------------------
# The other services


class Try:
    """A request to a service: when it came, when it was answered, and how."""

    __slots__ = ("kind", "ref", "body", "came", "ended", "did", "answer", "delivered")

    def __init__(self, kind, ref, body):
        self.kind, self.ref, self.body, self.came = kind, ref, body, time.time()
        self.ended = self.did = self.answer = None
        self.delivered = False


# A way to behave gives, for a request, how long it takes, whether it does what is asked, and what it answers.
def calm(most=0.03):
    return lambda rng: (rng.uniform(0, most), True, "ok")


def flaky(fails, most):
    def way(rng):
        if rng.random() < fails:
            return rng.uniform(0, most), rng.random() < 0.5, rng.choice([500, 503, "close", "close"])
        return rng.uniform(0, most), True, "ok"

    return way


def down(most, did=0.0):
    return lambda rng: (rng.uniform(0, most), rng.random() < did, rng.choice([500, 503, "close"]))


class Services:
    """Payments and mails, each on a port of its own. A reference is charged, and given back, once."""

    def __init__(self, seed):
        self.rng = random.Random(seed)
        self.lock = threading.Lock()
        self.ways = {"charge": calm(), "refund": calm(), "mail": calm()}
        self.special = {}  # (kind, ref): a list of ways, for the first tries of that one
        self.declines = 0.0  # how many charges are declined
        self.plan = {}  # ref: "approved" or "declined", decided beforehand
        self.tries = []
        self.charged = {}  # ref: (what was decided, amount)
        self.refunded = set()
        self.mails = {}  # ref: the tries that were accepted
        self.odd = []  # the requests that the specification does not have
        self.on_mail = None
        self.servers = [self.serve({"/charges": "charge", "/refunds": "refund"}), self.serve({"/messages": "mail"})]
        self.payments_url, self.mail_url = ["http://127.0.0.1:%d" % s.server_address[1] for s in self.servers]

    def serve(self, paths):
        services = self

        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"
            disable_nagle_algorithm = True

            def do_POST(self):
                services.handle(self, paths)

            def do_GET(self):
                services.handle(self, paths)

            do_PUT = do_GET

            def log_message(self, *args):
                pass

        class Server(socketserver.ThreadingMixIn, http.server.HTTPServer):
            daemon_threads = True
            request_queue_size = 1024

            def handle_error(self, request, client_address):
                pass  # a program that was killed in the middle of a request

        server = Server(("127.0.0.1", free_port()), Handler)
        threading.Thread(target=server.serve_forever, args=(0.1,), daemon=True).start()
        return server

    @staticmethod
    def body(h):
        if "chunked" in h.headers.get("Transfer-Encoding", "").lower():
            body = b""
            while True:
                size = int(h.rfile.readline().split(b";")[0], 16)
                body += h.rfile.read(size)
                h.rfile.readline()
                if size == 0:
                    return body
        return h.rfile.read(int(h.headers.get("Content-Length") or 0))

    def handle(self, h, paths):
        raw = self.body(h)
        kind = paths.get(h.path) if h.command == "POST" else None
        try:
            body = json.loads(raw)
            ref = body["reference"]
            assert isinstance(ref, str)
            if kind == "charge":
                assert type(body["amount"]) is int
            if kind == "mail":
                assert isinstance(body["to"], str) and isinstance(body["subject"], str)
        except (ValueError, KeyError, TypeError, AssertionError):
            kind = None
        if kind is None:
            with self.lock:
                if h.command == "POST":  # another may be a stranger, who looks for a port of its own
                    self.odd.append("%s %s %s" % (h.command, h.path, short(raw.decode("utf-8", "replace"))))
            return self.reply(h, 404, {"error": "not_found"})
        t = Try(kind, ref, body)
        with self.lock:
            self.tries.append(t)
            ways = self.special.get((kind, ref))
            wait, t.did, t.answer = (ways.pop(0) if ways else self.ways[kind])(self.rng)
        if kind == "mail" and self.on_mail:
            self.on_mail(ref)
        time.sleep(max(0, t.came + wait - time.time()))
        with self.lock:
            if t.did:
                said = self.do(t)
        if self.left(h):
            t.ended = time.time()
            h.close_connection = True
        elif t.answer == "close":
            t.ended = time.time()
            h.close_connection = True
            with contextlib.suppress(OSError):
                h.connection.shutdown(socket.SHUT_RDWR)
        elif t.answer == "ok":
            t.delivered = self.reply(h, 200, said)
            t.ended = time.time()
        else:
            self.reply(h, t.answer, {"error": "unavailable"})
            t.ended = time.time()

    def do(self, t):
        if t.kind == "charge":
            if t.ref not in self.charged:
                self.charged[t.ref] = (self.plan.get(t.ref) or ("declined" if self.rng.random() < self.declines else "approved"), t.body["amount"])
            return {"status": self.charged[t.ref][0]}
        if t.kind == "refund":
            self.refunded.add(t.ref)
            return {"status": "refunded"}
        self.mails.setdefault(t.ref, []).append(t)
        return {}

    @staticmethod
    def left(h):
        """Whether who asked did not wait for the answer."""
        try:
            return h.connection.recv(1, socket.MSG_PEEK | socket.MSG_DONTWAIT) == b""
        except BlockingIOError:
            return False
        except OSError:
            return True

    @staticmethod
    def reply(h, status, body):
        data = json.dumps(body).encode()
        head = "HTTP/1.1 %d %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n" % (status, http.client.responses[status], len(data))
        try:
            h.wfile.write(head.encode() + data)
            return True
        except OSError:
            h.close_connection = True
            return False

    def of(self, kind, ref):
        with self.lock:
            return [t for t in self.tries if t.kind == kind and t.ref == ref]


# --------------------------------------------------------------------------------------------------------------------------------
# The program


def marked(mark):
    """The processes that have the mark in their environment, whatever group they are in."""
    found = []
    for pid in os.listdir("/proc"):
        if pid.isdigit():
            try:
                with open("/proc/%s/environ" % pid, "rb") as f:
                    if mark.encode() in f.read().split(b"\0"):
                        found.append(int(pid))
            except OSError:
                pass
    return found


def kill_marked(mark):
    for pid in marked(mark):
        with contextlib.suppress(OSError):
            os.kill(pid, signal.SIGKILL)


class Program:
    """One ./run start, which may be killed and started again, each time with a port that is new."""

    def __init__(self, stage, directory, hold):
        self.stage, self.directory, self.hold = stage, directory, hold
        self.up = False  # it has listened, and nobody has killed it
        self.lives = 0
        self.process = None

    def start(self):
        if self.process and self.process.poll() is None:
            self.kill()
        self.port = free_port()
        self.lives += 1
        self.mark = "BOX_OFFICE_JUDGE=%s-%d-%d" % (self.stage.id, id(self), self.lives)
        env = dict(os.environ, PORT=str(self.port), DATABASE_URL=DATABASE % self.stage.database, PAYMENTS_URL=self.stage.services.payments_url, MAIL_URL=self.stage.services.mail_url)
        env.pop("HOLD_SECONDS", None)
        if self.hold is not None:
            env["HOLD_SECONDS"] = str(self.hold)
        name, value = self.mark.split("=")
        env[name] = value
        self.log = os.path.join(self.stage.logs, "%s-%d.log" % (self.stage.name, self.port))
        log = open(self.log, "ab")
        self.began = time.time()
        self.process = subprocess.Popen(["./run", "start"], cwd=self.directory, env=env, stdin=subprocess.DEVNULL, stdout=log, stderr=log, start_new_session=True)
        log.close()

    def wait(self, most=60.0):
        """Waits until it answers something. How long it may take is a check; that it takes more does not hide the others."""
        said = "nothing"
        while time.time() - self.began < most:
            if self.process.poll() is not None:
                self.stage.see("listens in 10 s", False, "./run start ended by itself, with %s: %s" % (self.process.returncode, self.last_words()))
                raise Fault("the program did not start")
            try:
                conn = http.client.HTTPConnection("127.0.0.1", self.port, timeout=5)
                conn.request("GET", "/events/1")
                status = conn.getresponse().status
                said = status
                conn.close()
                if status < 500:
                    took = time.time() - self.began
                    self.stage.see("listens in 10 s", took <= LISTEN + LISTEN_MARGIN + self.stage.slack(self.began), "it took %.1f s" % took)
                    self.up = True
                    return self
            except (OSError, http.client.HTTPException):
                pass
            time.sleep(0.03)
        self.stage.see("listens in 10 s", False, "after %.0f s, it answers %s to GET /events/1. It wrote: %s" % (most, said, self.last_words()))
        raise Fault("the program did not start")

    def last_words(self):
        try:
            with open(self.log, "rb") as f:
                return short(f.read()[-300:].decode("utf-8", "replace").strip())
        except OSError:
            return ""

    def kill(self):
        if self.up and self.process.poll() is not None:
            self.stage.see("stays up", False, "it ended by itself, with %s" % self.process.returncode)
        self.up = False
        self.stage.kills.append(time.time())
        with contextlib.suppress(OSError):
            os.killpg(self.process.pid, signal.SIGKILL)
        kill_marked(self.mark)
        self.process.wait()
        self.stage.kills.append(time.time())


# --------------------------------------------------------------------------------------------------------------------------------
# What a stage has


class Answer:
    def __init__(self, what, status, body, sent, came):
        self.what, self.status, self.body, self.sent, self.came = what, status, body, sent, came

    def __str__(self):
        return "%s answered %d %s" % (self.what, self.status, short(self.body))

    def is_(self, status, code=None):
        """This answer, if it has that status, and that code when it is an error."""
        if self.status != status or (code and (not isinstance(self.body, dict) or self.body.get("error") != code)):
            raise Fault("%s, and not %d%s" % (self, status, " " + code if code else ""))
        return self

    def error(self):
        return self.body.get("error") if self.status >= 400 and isinstance(self.body, dict) else None


class Event:
    def __init__(self, body, sections, name):
        self.id, self.name, self.sections = body["id"], name, sections  # {name: (price, capacity)}
        self.capacity = sum(c for _, c in sections.values())


class Order:
    """What the judge knows of an order: what it asked for, and what it was told."""

    def __init__(self, event, section, asked, key, answer):
        o = answer.body
        self.id, self.event, self.section, self.key = o["id"], event, section, key
        self.quantity, self.email, self.total = asked["quantity"], asked["email"], o["total"]
        self.asked = asked
        self.sent, self.came = answer.sent, answer.came
        self.waited = o["status"] == "waiting"
        self.at_once = o["status"] == "held" and answer.first  # it had its seats with no wait
        self.pay_sent = self.cancel_sent = False
        self.pay_ok = None  # what a pay that was accepted answered
        self.cancel_ok = None


def together(calls):
    """Does them all at the same moment, each in a thread. Gives what each gave, or raised."""
    gate = threading.Barrier(len(calls))
    out = [None] * len(calls)

    def one(i, call):
        gate.wait()
        try:
            out[i] = call()
        except Exception as e:
            out[i] = e

    threads = [threading.Thread(target=one, args=x) for x in enumerate(calls)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    for x in out:
        if isinstance(x, Exception) and not isinstance(x, (Fault, Gone)):
            raise x
    return out


def instant(text):
    if not isinstance(text, str) or "T" not in text.upper():
        raise Fault("%r is not a time of RFC 3339" % (text,))
    try:
        t = datetime.datetime.fromisoformat(text)
    except ValueError:
        raise Fault("%r is not a time of RFC 3339" % (text,)) from None
    if t.utcoffset() != datetime.timedelta(0):
        raise Fault("%r is not in UTC" % (text,))
    return t.timestamp()


def alike(a, b):
    """The same order, though its time may be written in another way."""
    times = [instant(x["expires_at"]) if x.get("expires_at") else None for x in (a, b)]
    if (times[0] is None) != (times[1] is None) or (times[0] and abs(times[0] - times[1]) > 1):
        return False
    return {**a, "expires_at": 0} == {**b, "expires_at": 0}


def whole(x):
    return type(x) is int


class Stage:
    COMMON = ["listens in 10 s", "stays up", "answers in 5 s", "answers only what the spec has"]
    AUDIT = ["settles", "one order for each key", "seats add up", "never more than the capacity", "charged once, and only what is paid", "refunds", "mails", "no mail twice", "what was promised is done", "report adds up"]

    def __init__(self, name, session, directory, seed, logs, run, before=None):
        self.name, self.session, self.directory, self.before, self.logs = name, session, directory, before, logs
        self.id = "%s_%s" % (run, name)
        self.rng = random.Random("%s/%s" % (seed, name))
        self.checks = {}  # name: its faults
        self.lock = threading.RLock()
        self.programs, self.kills, self.events, self.orders = [], [], {}, {}
        self.keys = 0
        self.seen_in = {}  # order: when it was first seen with seats
        self.seen_waiting = {}  # order: when it was last asked for, and was waiting
        self.services = Services(self.rng.random())
        self.lags, self.over, self.full = [], False, 0
        threading.Thread(target=self.feel, daemon=True).start()
        self.database = self.id.lower()
        psql('create database "%s"' % self.database)

    def end(self):
        self.over = True
        for p in self.programs:
            if p.process:
                if p.up:
                    self.see("stays up", p.process.poll() is None, "it ended by itself, with %s" % p.process.returncode)
                p.kill()
        psql('drop database if exists "%s" with (force)' % self.database)

    # What it says

    def see(self, check, good=True, detail=""):
        with self.lock:
            faults = self.checks.setdefault(check, [])
            if not good:
                faults.append(detail)
        return good

    @contextlib.contextmanager
    def on(self, check):
        """What fails inside is a fault of that check, and hides no other."""
        try:
            self.see(check)
            yield
        except Fault as e:
            self.see(check, False, str(e))
        except Gone as e:
            self.see(check, False, "no answer: %s" % e)
        except Exception as e:
            at = traceback.extract_tb(e.__traceback__)[-1]
            self.see(check, False, "what was answered could not be used: %s %s (judge.py:%d)" % (type(e).__name__, e, at.lineno))

    # The programs

    def program(self, hold=600, directory=None):
        p = Program(self, directory or self.directory, hold)
        self.programs.append(p)
        p.start()
        return p.wait()

    # How loaded the machine is

    def feel(self):
        """Measures all the time how long the database takes to ask for a password, which is some milliseconds, and whether it has
        no connections left: others use it, and then what the program does is not its fault."""
        hello = b"\0\3\0\0user\0postgres\0database\0postgres\0\0"
        hello = (len(hello) + 4).to_bytes(4, "big") + hello
        while not self.over:
            t = time.time()
            with contextlib.suppress(OSError), socket.create_connection(POSTGRES_AT, 10) as c:
                c.settimeout(10)
                c.sendall(hello)
                said = c.recv(500)
                if said[:1] == b"E" and b"C53300\0" in said:
                    self.full += 1
            now = time.time()
            self.lags.append((t, now, now - t))
            time.sleep(0.15)

    def slack(self, since):
        """What a machine that is loaded adds to a bound, for something that began then: nothing, if it is not."""
        now, most = time.time(), 0
        for t, end, lag in reversed(self.lags):
            if end < since - 0.5:
                break
            most = max(most, lag)
        if self.lags:
            most = max(most, now - self.lags[-1][1] - 0.15)  # the one that has not ended yet
        return min(6.0, 5 * most)

    def live(self):
        return [p for p in self.programs if p.up]

    # The requests

    def call(self, method, path, body=None, key=None, raw=None, on=None, most=20.0):
        """A request, with a connection of its own. Raises Gone if there is no answer."""
        p = on or self.rng.choice(self.live() or self.programs)
        life = p.lives if p.up else None
        headers = {"Connection": "close", "Accept": "application/json"}
        data = raw if raw is not None else json.dumps(body, ensure_ascii=False).encode() if body is not None else None
        if data is not None:
            headers["Content-Type"] = "application/json"
        if key is not None:
            headers["Idempotency-Key"] = key
        what = "%s %s%s" % (method, path, " " + short(data.decode("utf-8", "replace"), 150) if data is not None else "")
        sent = time.time()
        try:
            conn = http.client.HTTPConnection("127.0.0.1", p.port, timeout=most)
            conn.request(method, path, data, headers)
            res = conn.getresponse()
            text = res.read()
            conn.close()
        except (OSError, http.client.HTTPException) as e:
            took = time.time() - sent
            time.sleep(0.05)
            if p.up and p.lives == life:
                if isinstance(e, TimeoutError):
                    self.see("answers in 5 s", False, "%s had no answer in %.0f s" % (what, took))
                else:
                    self.see("answers only what the spec has", False, "%s had no answer: %s" % (what, e or type(e).__name__))
            raise Gone("%s: %s" % (what, e or type(e).__name__)) from None
        came = time.time()
        self.see("answers in 5 s", came - sent <= ANSWER + ANSWER_MARGIN or came - sent <= ANSWER + ANSWER_MARGIN + self.slack(sent), "%s took %.1f s" % (what, came - sent))
        try:
            answer = Answer(what, res.status, json.loads(text), sent, came)
        except ValueError:
            answer = Answer(what, res.status, text.decode("utf-8", "replace"), sent, came)
        good = isinstance(answer.body, dict) and (res.status in (200, 201) or CODES.get(answer.error()) == res.status)
        self.see("answers only what the spec has", good, str(answer))
        return answer

    def insist(self, method, path, body=None, key=None, most=90.0):
        """The same, asked again until there is an answer, as a client does while programs are killed."""
        end, first, tries = time.time() + most, None, 0
        while True:
            try:
                t = time.time()
                first = first or t
                tries += 1
                answer = self.call(method, path, body, key)
                answer.sent, answer.first = first, tries == 1
                return answer
            except Gone:
                if time.time() > end:
                    raise
                time.sleep(self.rng.uniform(0.02, 0.1))

    def new_key(self):
        with self.lock:
            self.keys += 1
            return "%s-%d-%s" % (self.name, self.keys, hashlib.sha1(self.id.encode()).hexdigest()[:8])

    def event(self, capacity=100, price=1000, sections=None, name=None, on=None):
        """An event. In session 2, one of price and capacity has the section general."""
        name = name or "Event of %s" % self.name
        if sections:
            body = {"name": name, "sections": [{"name": n, "price": p, "capacity": c} for n, (p, c) in sections.items()]}
        else:
            body = {"name": name, "price": price, "capacity": capacity}
        answer = self.call("POST", "/events", body, on=on).is_(201)
        e = Event(answer.body, sections or {"general": (price, capacity)}, name)
        self.events[e.id] = e
        return e

    def asking(self, event, quantity=1, section=None, wait=None, email=None):
        body = {"event": event.id, "email": email or "ana%d@example.com" % self.rng.randrange(10**6), "quantity": quantity}
        if section:
            body["section"] = section
        if wait is not None:
            body["wait"] = wait
        return body

    def order(self, event, quantity=1, section=None, wait=None, email=None, key=None, on=None, insist=False, body=None):
        """Asks for an order. Gives the answer, whose order, if it made one, is remembered and is in .order."""
        body = body or self.asking(event, quantity, section, wait, email)
        key = key or self.new_key()
        if insist:
            answer = self.insist("POST", "/orders", body, key)
        else:
            answer = self.call("POST", "/orders", body, key, on=on)
            answer.first = True
        answer.order = None
        if answer.status == 201:
            o = Order(event, section or next(iter(event.sections)), body, key, answer)
            self.known(answer.body, answer.sent, answer.came)
            with self.lock:
                answer.order = self.orders.setdefault(o.id, o)
        return answer

    def bought(self, event, quantity=1, section=None, wait=None, email=None):
        """An order that has to be made, checked."""
        a = self.order(event, quantity, section, wait, email).is_(201)
        self.check_order(a.body, a.order)
        return a.order

    def get(self, order, on=None):
        a = self.call("GET", "/orders/%d" % order.id, on=on).is_(200)
        self.known(a.body, a.sent, a.came)
        self.check_order(a.body, order)
        return a.body

    def pay(self, order, on=None, insist=False):
        order.pay_sent = True
        path = "/orders/%d/pay" % order.id
        a = self.insist("POST", path) if insist else self.call("POST", path, on=on)
        if a.status == 200:
            order.pay_ok = a.body
        return a

    def cancel(self, order, on=None, insist=False):
        order.cancel_sent = True
        path = "/orders/%d/cancel" % order.id
        a = self.insist("POST", path) if insist else self.call("POST", path, on=on)
        if a.status == 200:
            with self.lock:
                order.cancel_ok = order.cancel_ok or a.body
        return a

    def reach(self, order, status, most=15.0):
        """Waits for the order to have a status."""
        end = time.time() + most
        while True:
            o = self.get(order)
            if o["status"] == status:
                return o
            if time.time() > end:
                raise Fault("the order %d is %s after %.0f s, and not %s" % (order.id, o["status"], most, status))
            time.sleep(0.04)

    def paid(self, event, quantity=1, section=None, email=None):
        o = self.bought(event, quantity, section, email=email)
        self.pay(o).is_(200)
        self.reach(o, "paid")
        return o

    def look(self, event):
        return self.call("GET", "/events/%d" % event.id).is_(200).body

    def list(self, event, insist=False):
        """All the orders of an event, page after page. It takes them in the order they come."""
        found, before = {}, ""
        while True:
            path = "/orders?event=%d%s" % (event.id, before)
            a = (self.insist("GET", path) if insist else self.call("GET", path)).is_(200)
            page = a.body["orders"]
            fresh = [o for o in page if o["id"] not in found]
            for o in page:
                self.known(o, a.sent, a.came)
                found[o["id"]] = o
            if not fresh:
                return found
            before = "&before=%d" % page[-1]["id"]

    def known(self, o, sent, came):
        """Remembers when an order was seen waiting, and when with its seats."""
        with self.lock:
            if o.get("status") == "waiting":
                self.seen_waiting[o["id"]] = max(sent, self.seen_waiting.get(o["id"], 0))
            elif o.get("status") not in ("cancelled", None):
                self.seen_in[o["id"]] = min(came, self.seen_in.get(o["id"], came))

    # What has to be true

    def check_order(self, o, order=None):
        """The shape of an order, and that it is what was asked for."""
        for field, kind in [("id", int), ("event", int), ("email", str), ("quantity", int), ("total", int), ("status", str)] + ([("section", str)] if self.session == 2 else []):
            if type(o.get(field)) is not kind:
                raise Fault("the order has no good %s: %s" % (field, short(o)))
        if o["status"] not in STATES + (["waiting"] if self.session == 2 else []):
            raise Fault("there is no such status: %s" % short(o))
        if "expires_at" not in o:
            raise Fault("the order has no expires_at: %s" % short(o))
        if o["status"] == "held":
            instant(o["expires_at"])
        elif o["expires_at"] is not None:
            raise Fault("expires_at is not null, and the order is not held: %s" % short(o))
        if order:
            want = {"id": order.id, "event": order.event.id, "email": order.email, "quantity": order.quantity, "total": order.total}
            if self.session == 2:
                want["section"] = order.section
            for field, value in want.items():
                if o[field] != value:
                    raise Fault("the %s of the order is %s, and it has to be %s: %s" % (field, short(o[field]), short(value), short(o)))

    def check_event(self, body, event, orders=None):
        """The shape of an event, that its seats add up and, if its orders are given, that they are those."""
        parts = [("the event %d" % event.id, body, event.capacity, None)]
        if self.session == 2:
            sections = body.get("sections")
            if not isinstance(sections, list) or [x.get("name") for x in sections] != list(event.sections):
                raise Fault("the sections are not %s: %s" % (list(event.sections), short(body)))
            if "price" in body:
                raise Fault("the event still has a price: %s" % short(body))
            for x in sections:
                price, capacity = event.sections[x["name"]]
                if x.get("price") != price:
                    raise Fault("the price of %s is not %d: %s" % (x["name"], price, short(body)))
                parts.append(("the section %s of the event %d" % (x["name"], event.id), x, capacity, x["name"]))
        elif body.get("price") != event.sections["general"][0]:
            raise Fault("the price is not %d: %s" % (event.sections["general"][0], short(body)))
        if body.get("name") != event.name or body.get("id") != event.id:
            raise Fault("the event is not %d, %s: %s" % (event.id, event.name, short(body)))
        for what, x, capacity, section in parts:
            held, sold, free = x.get("held"), x.get("sold"), x.get("free")
            if not (whole(held) and whole(sold) and whole(free) and x.get("capacity") == capacity):
                raise Fault("%s has no good capacity, held, sold and free: %s" % (what, short(body)))
            if held < 0 or sold < 0 or held + sold > capacity:
                raise Fault("%s has %d held and %d sold, of %d" % (what, held, sold, capacity))
            if free != capacity - held - sold:
                raise Fault("%s has %d held, %d sold and %d free, of %d" % (what, held, sold, free, capacity))
            if orders is not None:
                mine = [o for o in orders if section is None or o["section"] == section]
                want = [sum(o["quantity"] for o in mine if o["status"] in states) for states in (HOLDS, SOLD)]
                if [held, sold] != want:
                    raise Fault("%s says %d held and %d sold, and its orders have %d and %d" % (what, held, sold, *want))

    def check_report(self, body, event, orders):
        states = STATES + (["waiting"] if self.session == 2 else [])
        want = {s: sum(o["status"] == s for o in orders) for s in states}
        if body.get("orders") != want:
            raise Fault("the report of the event %d says %s, and there are %s" % (event.id, short(body.get("orders")), short(want)))
        revenue = {s: sum(o["total"] for o in orders if o["status"] in SOLD and o.get("section", "general") == s) for s in event.sections}
        if body.get("revenue") != sum(revenue.values()):
            raise Fault("the report of the event %d has a revenue of %s, and it is %d" % (event.id, short(body.get("revenue")), sum(revenue.values())))
        if self.session == 2 and body.get("sections") != revenue:
            raise Fault("the report of the event %d says of its sections %s, and it is %s" % (event.id, short(body.get("sections")), short(revenue)))

    @contextlib.contextmanager
    def watch(self, events, every=0.03):
        """Looks at the events all the time: at no moment may there be too many seats."""
        stop = threading.Event()

        def loop():
            while not stop.is_set():
                for e in list(events):
                    with contextlib.suppress(Gone):
                        a = self.call("GET", "/events/%d" % e.id)
                        if a.status == 200:
                            with self.on("never more than the capacity"):
                                self.check_event(a.body, e)
                stop.wait(every)

        t = threading.Thread(target=loop, daemon=True)
        t.start()
        try:
            yield
        finally:
            stop.set()
            t.join(30)

    @contextlib.contextmanager
    def sample(self, events, every=0.05):
        """Asks for the orders of the events all the time, to know who had seats while who waited."""
        stop = threading.Event()

        def loop():
            while not stop.is_set():
                for e in list(events):
                    with contextlib.suppress(Gone, Fault):
                        self.list(e)
                stop.wait(every)

        t = threading.Thread(target=loop, daemon=True)
        t.start()
        try:
            yield
        finally:
            stop.set()
            t.join(30)

    def expected_mails(self, o, order):
        found = []
        if o["status"] in ("paid", "refunding", "refunded"):
            found.append("paid-%d" % o["id"])
        if o["status"] == "refunded":
            found.append("refunded-%d" % o["id"])
        if order.waited and o["status"] not in ("waiting", "cancelled"):
            found.append("held-%d" % o["id"])
        return found

    def settle(self, events, most=SETTLE, until=()):
        """Waits until no order is on its way, and every mail has gone. Gives the orders of each event. Nobody says how long this takes, so
        it waits while there are fewer and fewer, and gives up when nothing has changed for a while."""
        end, last, least = time.time() + most, time.time() + 180, None
        while True:
            lists = {e.id: self.list(e, insist=True) for e in events}
            every = [o for orders in lists.values() for o in orders.values()]
            stuck = [o for o in every if o["status"] in ("paying", "refunding") + tuple(until)]
            with self.services.lock:
                missing = [m for o in every if o["id"] in self.orders for m in self.expected_mails(o, self.orders[o["id"]]) if m not in self.services.mails]
            left = len(stuck) + len(missing)
            if least is None or left < least:
                least, end = left, min(last, time.time() + most)
            if not left or time.time() > end:
                self.see("settles", not stuck, "for %.0f s, with services that work, %d orders have not got to their end, as %s" % (most, len(stuck), short(stuck[0]) if stuck else ""))
                return lists
            time.sleep(0.15)

    def audit(self, events, most=SETTLE, until=()):
        """After everything, with services that work: each order is where it must, and the services were told what they must."""
        self.settle(events, most, until)
        time.sleep(1.2)  # a mail that goes twice needs a moment
        orders = {}
        for e in events:
            # The seats and the report are those of the orders, if none moved while they were asked for.
            for i in range(60):
                before = self.list(e, insist=True)
                seats = self.insist("GET", "/events/%d" % e.id).is_(200).body
                report = self.insist("GET", "/events/%d/report" % e.id).is_(200).body
                after = self.list(e, insist=True)
                if before == after:
                    break
                time.sleep(0.2)
            orders.update(after)
            with self.on("seats add up"):
                self.check_event(seats, e, after.values())
            with self.on("report adds up"):
                self.check_report(report, e, after.values())
            with self.on("never more than the capacity"):
                for name, (_, capacity) in e.sections.items():
                    taken = sum(o["quantity"] for o in after.values() if o["status"] in HOLDS | SOLD and o.get("section", "general") == name)
                    if taken > capacity:
                        raise Fault("the orders of the event %d have %d seats of %s, which has %d" % (e.id, taken, name, capacity))
        ids = {e.id for e in events}
        mine = {i: o for i, o in self.orders.items() if o.event.id in ids}
        self.audit_orders(orders, mine)
        self.audit_services(orders, mine)
        return orders

    def audit_orders(self, orders, mine):
        for check in ("one order for each key", "what was promised is done"):
            self.see(check)
        keys = {}
        for i, order in mine.items():
            self.see("one order for each key", keys.setdefault(order.key, i) == i, "the key %s has the orders %d and %d" % (order.key, keys[order.key], i))
            if not self.see("what was promised is done", i in orders, "the order %d was answered with 201, and is not in the list of its event" % i):
                continue
            o = orders[i]
            with self.on("what was promised is done"):
                self.check_order(o, order)
                s = o["status"]
                if not order.pay_sent and s in ("paying", "paid", "declined", "refunding", "refunded"):
                    raise Fault("nobody asked to pay the order %d, and it is %s" % (i, s))
                if not order.cancel_sent and s in ("cancelled", "refunding", "refunded"):
                    raise Fault("nobody asked to cancel the order %d, and it is %s" % (i, s))
                if order.pay_ok and s not in ("paying", "paid", "declined", "refunding", "refunded"):
                    raise Fault("to pay the order %d was answered with 200, %s, and it is %s" % (i, order.pay_ok.get("status"), s))
                if order.cancel_ok:
                    said = order.cancel_ok.get("status")
                    if said not in ("cancelled", "refunding", "refunded") or s not in ((said,) if said == "cancelled" else ("refunding", "refunded")):
                        raise Fault("to cancel the order %d was answered with 200, %s, and it is %s" % (i, said, s))
        for i in orders:
            self.see("one order for each key", i in mine, "there is an order that nobody was told of: %s" % short(orders[i]))

    def audit_services(self, orders, mine):
        with self.services.lock:
            charged, refunded = dict(self.services.charged), set(self.services.refunded)
            mails = {k: list(v) for k, v in self.services.mails.items()}
            tries, odd = list(self.services.tries), list(self.services.odd)
        for check in ("charged once, and only what is paid", "refunds", "mails", "no mail twice"):
            self.see(check)
        for x in odd:
            self.see("mails" if "/messages" in x else "refunds" if "/refunds" in x else "charged once, and only what is paid", False, "a request that is not of the spec: %s" % x)
        every = {**{i: None for i in self.orders}, **{i: None for i in orders}}
        for t in tries:
            kinds = {"charge": ["order"], "refund": ["order"], "mail": ["paid", "refunded"] + (["held"] if self.session == 2 else [])}[t.kind]
            check = {"charge": "charged once, and only what is paid", "refund": "refunds", "mail": "mails"}[t.kind]
            word, _, number = t.ref.rpartition("-")
            if not self.see(check, word in kinds and number.isdigit() and int(number) in every, "there is no order for the reference %s" % t.ref):
                continue
            i = int(number)
            if i not in orders or i not in mine:
                continue
            o = orders[i]
            s = o["status"]
            if t.kind == "charge":
                self.see(check, t.body["amount"] == o["total"], "the order %d is of %d, and %d were charged" % (i, o["total"], t.body["amount"]))
                self.see(check, s in ("paying", "paid", "declined", "refunding", "refunded"), "the order %d is %s, and it was charged" % (i, s))
            elif t.kind == "refund":
                self.see(check, s in ("refunding", "refunded"), "the order %d is %s, and its money was given back" % (i, s))
            else:
                self.see(check, t.body["to"] == o["email"], "the mail %s went to %s, and not to %s" % (t.ref, t.body["to"], o["email"]))
                if word == "paid":
                    self.see(check, t.body["subject"] == "Your tickets for " + mine[i].event.name, "the mail %s has the subject %s" % (t.ref, t.body["subject"]))
                    self.see(check, s in ("paid", "refunding", "refunded"), "the order %d is %s, and has a mail that says it is paid" % (i, s))
                if word == "refunded":
                    self.see(check, s == "refunded", "the order %d is %s, and has a mail that says it is refunded" % (i, s))
                if word == "held":
                    self.see(check, not mine[i].at_once, "the order %d did not wait, and has a mail held-%d" % (i, i))
                    self.see(check, s != "waiting", "the order %d waits, and has a mail held-%d" % (i, i))
        for i, o in orders.items():
            if i not in mine:
                continue
            decided = charged.get("order-%d" % i, (None, 0))[0]
            s = o["status"]
            if s in ("paid", "refunding", "refunded"):
                self.see("charged once, and only what is paid", decided == "approved", "the order %d is %s, and its charge was %s" % (i, s, decided or "never made"))
            if s == "declined":
                self.see("charged once, and only what is paid", decided == "declined", "the order %d is declined, and its charge was %s" % (i, decided or "never made"))
            if s == "refunded":
                self.see("refunds", "order-%d" % i in refunded, "the order %d is refunded, and its money was not given back" % i)
            for m in self.expected_mails(o, mine[i]):
                self.see("mails", m in mails, "the order %d is %s, and the mail %s never went" % (i, s, m))
        for ref, accepted in mails.items():
            accepted.sort(key=lambda t: t.came)
            # Another one is a fault if the answer to one before did arrive, and nobody was killed around then.
            for n, t in enumerate(accepted[:-1]):
                killed = any(t.came - 0.5 <= k <= t.ended + 2.5 for k in self.kills if t.ended)
                if t.delivered and t.ended and not killed:
                    self.see("no mail twice", False, "%s was accepted, with an answer, and was sent again %.1f s later" % (ref, accepted[n + 1].came - t.came))
                    break

    def in_order(self, check, events):
        """Nobody passed: no order had its seats while another, answered before this one was sent, still waited after that."""
        self.see(check)
        ids = {e.id for e in events}
        with self.lock:
            orders = [o for o in self.orders.values() if o.event.id in ids]
            seen_in, seen_waiting = dict(self.seen_in), dict(self.seen_waiting)
        for a in orders:
            if a.id not in seen_waiting:
                continue
            for b in orders:
                if b.event is a.event and b.section == a.section and a.came < b.sent and b.id in seen_in and seen_in[b.id] < seen_waiting[a.id]:
                    self.see(check, False, "the order %d of %d seats waited when the order %d of %d, which came after, had its seats" % (a.id, a.quantity, b.id, b.quantity))

    def none_forgotten(self, check, event, most=SOON + SOON_MARGIN):
        """There may be no seats for who waits first: if there are, they are taken in 2 seconds."""
        with self.on(check):
            since = {}  # (section, who may be the first): since when they fit
            end = time.time() + 30
            while time.time() < end:
                before = self.list(event, insist=True)
                seats = {x["name"]: x["free"] for x in self.insist("GET", "/events/%d" % event.id).is_(200).body["sections"]}
                if self.list(event, insist=True) == before:
                    now, fit = time.time(), {}
                    for section in event.sections:
                        waits = [self.orders[i] for i, o in before.items() if o["status"] == "waiting" and o["section"] == section and i in self.orders]
                        # Those that may be the first: none that waits was answered before they were sent.
                        first = [b for b in waits if not any(a.came < b.sent for a in waits)]
                        if first and all(b.quantity <= seats[section] for b in first):
                            who = (section, tuple(b.id for b in first))
                            fit[who] = since.get(who, now)
                            if now - fit[who] > most + self.slack(fit[who]):
                                raise Fault("%s of the event %d has %d seats free, and the order %d of %d, the first one, waits for %.0f s" % (section, event.id, seats[section], first[0].id, first[0].quantity, now - fit[who]))
                    since = fit
                    if not since:
                        return
                time.sleep(0.1)


# --------------------------------------------------------------------------------------------------------------------------------
# The stages


def rules(s):
    """Every rule by hand, one request after another. HOLD_SECONDS is not there, so seats are held for 600 seconds."""
    p = s.program(hold=None)
    two = s.session == 2
    sv = s.services

    def refuse(check, path, bodies, status, code, key=False):
        for body in bodies:
            with s.on(check):
                raw = body if isinstance(body, bytes) else json.dumps(body).encode()
                s.call("POST", path, raw=raw, key=s.new_key() if key else None).is_(status, code)

    good = {"name": "Hamlet", "price": 2500, "capacity": 300}
    with s.on("an event is made, and read"):
        a = s.call("POST", "/events", good).is_(201)
        hamlet = Event(a.body, {"general": (2500, 300)}, "Hamlet")
        s.check_event(a.body, hamlet, [])
        s.check_event(s.look(hamlet), hamlet, [])
    with s.on("the limits of an event are allowed"):
        for change in [{"name": "a"}, {"name": "é" * 100}, {"name": " El señor de Ñandú, «2» "}, {"price": 1}, {"price": 10000000}, {"capacity": 1}, {"capacity": 100000}]:
            body = {**good, **change}
            a = s.call("POST", "/events", body).is_(201)
            s.check_event(s.look(Event(a.body, {}, "")), Event(a.body, {"general": (body["price"], body["capacity"])}, body["name"]), [])
    bad = [{k: v for k, v in good.items() if k != gone} for gone in good]
    bad += [{**good, "name": x} for x in ("", "   ", "a" * 101, 5, None, ["a"])]
    bad += [{**good, "price": x} for x in (0, -1, 10000001, 10**20, "2500", 25.5, None, True)]
    bad += [{**good, "capacity": x} for x in (0, -5, 100001, 10**20, "300", 1.5, None, [])]
    refuse("an event that is invalid", "/events", bad + [{}], 422, "invalid")
    not_json = [b"", b'{"name": "Hamlet", ', b"hello", b"{'name': 'Hamlet'}"]
    refuse("a body that is not JSON", "/events", not_json, 400, "bad_json")
    refuse("a body that is not JSON", "/orders", not_json, 400, "bad_json", key=True)
    refuse("JSON that is not an object", "/events", [[], [good]], 422, "invalid")
    refuse("JSON that is not an object", "/orders", [[], [good]], 422, "invalid", key=True)
    with s.on("JSON that is not an object"):
        for path in ("/events", "/orders"):
            for body in ("Hamlet", 7):  # some take for JSON only objects and arrays
                a = s.call("POST", path, body, key=s.new_key())
                if a.error() not in ("invalid", "bad_json"):
                    raise Fault("%s, and not 422 invalid" % a)
    with s.on("what is not there"):
        for path in ("/events/987654321", "/events/987654321/report", "/orders/987654321", "/events/99999999999999999999999", "/orders/99999999999999999999999", "/events/hamlet", "/orders/seven", "/nothing", "/events/1/nothing"):
            s.call("GET", path).is_(404, "not_found")
        for path in ("/orders/987654321/pay", "/orders/987654321/cancel", "/orders/99999999999999999999999/pay", "/nothing"):
            s.call("POST", path).is_(404, "not_found")
        s.call("POST", "/orders", {"event": 987654321, "email": "ana@example.com", "quantity": 1}, key=s.new_key()).is_(404, "not_found")

    play = s.event(300, 2500, name="Los días: 1/2 «é»")
    ask = {"event": play.id, "email": "ana@example.com", "quantity": 2}
    with s.on("an order that is invalid"):
        bad = [{k: v for k, v in ask.items() if k != gone} for gone in ask]
        bad += [{**ask, "quantity": x} for x in (0, 11, -1, 10**20, "2", 1.5, None, True)]
        bad += [{**ask, "email": x} for x in ("", "ana", "@example.com", "ana@", "@", 5, None)]
        bad += [{**ask, "event": x} for x in (str(play.id), None, [play.id])]
        refuse("an order that is invalid", "/orders", bad + [{}], 422, "invalid", key=True)
        s.check_event(s.look(play), play, [])
    with s.on("an order with no key"):
        s.call("POST", "/orders", ask).is_(400, "missing_key")
        for key in ("", "k" * 101):  # the spec does not say which of the two
            a = s.call("POST", "/orders", ask, key=key)
            if a.error() not in ("missing_key", "invalid"):
                raise Fault("%s, with a key of %d characters" % (a, len(key)))
        s.check_event(s.look(play), play, [])
    with s.on("an order is made, and read"):
        a = s.order(play, 2, email="ana@example.com").is_(201)
        s.check_order(a.body, a.order)
        if a.body["status"] != "held" or a.body["total"] != 5000 or a.body["event"] != play.id:
            raise Fault("%s, and not held, with a total of 5000" % a)
        if not alike(s.get(a.order), a.body):
            raise Fault("it was made as %s, and is read as %s" % (short(a.body), short(s.get(a.order))))
        for quantity, email in ((1, "a@b"), (10, "ñandú+1@example.com")):
            s.bought(play, quantity, email=email)
        s.order(play, 1, key="k" * 100).is_(201)
    with s.on("seats are held for 600 s if nobody says"):
        a = s.order(play, 1).is_(201)
        left = instant(a.body["expires_at"]) - (a.sent + a.came) / 2
        if abs(left - 600) > 3 + a.came - a.sent:
            raise Fault("it expires in %.1f s" % left)
    with s.on("a key again gives the same order"):
        a = s.order(play, 3).is_(201)
        for _ in range(2):
            b = s.call("POST", "/orders", a.order.asked, key=a.order.key).is_(201)
            if not alike(b.body, a.body):
                raise Fault("%s, and the first time it was %s" % (b, short(a.body)))
        s.cancel(a.order).is_(200)
        b = s.call("POST", "/orders", a.order.asked, key=a.order.key).is_(201)
        if not alike(b.body, s.get(a.order)) or b.body["status"] != "cancelled":
            raise Fault("%s, and the order is %s" % (b, short(s.get(a.order))))
    with s.on("a key for another order"):
        a = s.order(play, 1).is_(201)
        for change in ({"quantity": 2}, {"email": "eva@example.com"}, {"event": hamlet.id}):
            s.call("POST", "/orders", {**a.order.asked, **change}, key=a.order.key).is_(422, "key_reused")
    with s.on("a refused request leaves its key free"):
        small, key = s.event(2, 100), s.new_key()
        s.order(small, 3, key=key).is_(409, "sold_out")
        s.call("POST", "/orders", {**ask, "quantity": 0}, key=key).is_(422, "invalid")
        s.call("POST", "/orders", {**ask, "event": 987654321}, key=key).is_(404, "not_found")
        s.order(small, 2, key=key).is_(201)
        s.check_event(s.look(small), small, s.list(small).values())
    with s.on("sold out"):
        small = s.event(5, 100)
        first = s.bought(small, 3)
        s.order(small, 3).is_(409, "sold_out")
        s.bought(small, 2)
        s.order(small, 1).is_(409, "sold_out")
        s.call("POST", "/orders", first.asked, key=first.key).is_(201)
        s.cancel(first).is_(200)
        s.bought(small, 3)
        s.check_event(s.look(small), small, s.list(small).values())

    # Each state, with an order that gets to it.
    show = s.event(50, 1500, name="Señal «y» ruido")
    slow = lambda rng: (1.2, True, "ok")
    state = {}
    with s.on("an order is paid"):
        o = state["paid"] = s.bought(show, 2)
        sv.special["charge", "order-%d" % o.id] = [slow]
        a = s.pay(o).is_(200)
        s.check_order(a.body, o)
        if a.body["status"] != "paying":
            raise Fault("%s, and not paying, while the payments think" % a)
        b = s.pay(o).is_(200)
        if b.body["status"] != "paying":
            raise Fault("%s, when it was paying" % b)
        s.cancel(o).is_(409, "wrong_state")
        o.cancel_sent = False
        s.check_event(s.look(show), show, s.list(show).values())
        s.reach(o, "paid")
        if s.pay(o).is_(200).body["status"] != "paid":
            raise Fault("it was paid, and to pay it again changed it")
        s.check_event(s.look(show), show, s.list(show).values())
    with s.on("an order is declined, and its seats are free"):
        o = state["declined"] = s.bought(show, 4)
        sv.plan["order-%d" % o.id] = "declined"
        s.pay(o).is_(200)
        s.reach(o, "declined")
        s.check_event(s.look(show), show, s.list(show).values())
    with s.on("an order that is held is cancelled"):
        o = state["cancelled"] = s.bought(show, 3)
        for _ in range(2):
            a = s.cancel(o).is_(200)
            s.check_order(a.body, o)
            if a.body["status"] != "cancelled":
                raise Fault("%s, and not cancelled" % a)
        s.check_event(s.look(show), show, s.list(show).values())
    with s.on("an order that is paid is refunded"):
        o = state["refunded"] = s.paid(show, 5)
        sv.special["refund", "order-%d" % o.id] = [slow]
        for _ in range(2):
            a = s.cancel(o).is_(200)
            s.check_order(a.body, o)
            if a.body["status"] != "refunding":
                raise Fault("%s, and not refunding" % a)
        s.pay(o).is_(409, "wrong_state")
        s.check_event(s.look(show), show, s.list(show).values())
        s.check_report(s.call("GET", "/events/%d/report" % show.id).is_(200).body, show, s.list(show).values())
        s.reach(o, "refunded")
        if s.cancel(o).is_(200).body["status"] != "refunded":
            raise Fault("it was refunded, and to cancel it again changed it")
        s.check_event(s.look(show), show, s.list(show).values())
    with s.on("what cannot be done to an order as it is"):
        for name in ("declined", "cancelled", "refunded"):
            if name in state:
                s.call("POST", "/orders/%d/pay" % state[name].id).is_(409, "wrong_state")
        if "declined" in state:
            s.call("POST", "/orders/%d/cancel" % state["declined"].id).is_(409, "wrong_state")

    with s.on("the list of orders"):
        long, other = s.event(500, 100), s.event(500, 100)
        ids = []
        for i in range(57):
            ids.append(s.order(long, 1).is_(201).order.id)
            if i % 10 == 0:
                s.order(other, 1).is_(201)
        ids.reverse()

        def page(rest=""):
            body = s.call("GET", "/orders?event=%d%s" % (long.id, rest)).is_(200).body
            for o in body["orders"]:
                s.check_order(o, s.orders.get(o["id"]))
            return [o["id"] for o in body["orders"]]

        for rest, want in (("", ids[:50]), ("&before=%d" % ids[49], ids[50:]), ("&before=%d" % ids[2], ids[3:53]), ("&before=%d" % ids[-1], [])):
            if page(rest) != want:
                raise Fault("GET /orders?event=%d%s gives %s, and not %s" % (long.id, rest, short(page(rest)), short(want)))
        a = s.call("GET", "/orders?event=%d" % hamlet.id).is_(200)
        if a.body["orders"] != []:
            raise Fault("%s, and it has no orders" % a)
    with s.on("the report"):
        s.check_report(s.call("GET", "/events/%d/report" % hamlet.id).is_(200).body, hamlet, [])
        s.bought(show, 1)
        s.check_report(s.call("GET", "/events/%d/report" % show.id).is_(200).body, show, s.list(show).values())
    with s.on("the report of much money"):
        rich = s.event(1000, 10000000)
        orders = [s.bought(rich, 10) for _ in range(23)]
        for o in orders:
            s.pay(o).is_(200)
        for o in orders:
            s.reach(o, "paid")
        body = s.call("GET", "/events/%d/report" % rich.id).is_(200).body
        if body.get("revenue") != 2300000000:
            raise Fault("it has a revenue of %s, and it is 2300000000" % short(body.get("revenue")))
    s.audit(list(s.events.values()))


def expiry(s):
    """Seats held for 3 seconds, with two programs at once."""
    hold = 3
    p, q = s.program(hold), s.program(hold)
    sv = s.services

    def expires(event, order, body):
        """Follows an order until it has expired, and its seats are free."""
        at = instant(body["expires_at"])
        if abs(at - (order.sent + order.came) / 2 - hold) > 1.5 + order.came - order.sent:
            raise Fault("it was held for %d s, and it says it expires in %.1f" % (hold, at - order.came))
        while True:
            o = s.get(order)
            now = time.time()
            if o["status"] == "expired":
                if now < at - 1:
                    raise Fault("it expired %.1f s before its time" % (at - now))
                break
            if now > at + SOON + SOON_MARGIN + s.slack(at):
                raise Fault("%.1f s after its time the order is %s" % (now - at, o["status"]))
            time.sleep(0.05)
        while s.look(event)["free"] != event.capacity:
            if time.time() > at + SOON + SOON_MARGIN + s.slack(at):
                raise Fault("%.1f s after its time the seats are not free: %s" % (time.time() - at, short(s.look(event))))
            time.sleep(0.05)

    jobs = []

    def alone(delay):
        def run():
            time.sleep(delay)
            with s.on("an order that is held expires in its time"):
                e = s.event(10)
                a = s.order(e, 4).is_(201)
                expires(e, a.order, a.body)
                s.pay(a.order).is_(409, "wrong_state")
                s.cancel(a.order).is_(409, "wrong_state")
                a.order.pay_sent = a.order.cancel_sent = False
                if s.call("POST", "/orders", a.order.asked, key=a.order.key).is_(201).body["status"] != "expired":
                    raise Fault("its key gives another state")

        return run

    def paying():
        with s.on("an order that is paying does not expire"):
            e = s.event(10)
            orders = [s.bought(e, 2) for _ in range(3)]
            for o in orders:
                sv.special["charge", "order-%d" % o.id] = [down(0.2)] * 1000
                s.pay(o).is_(200)
            time.sleep(hold + SOON + 1.5)
            for o in orders:
                if s.get(o)["status"] != "paying":
                    raise Fault("it was paying, and it is %s" % s.get(o)["status"])
            s.check_event(s.look(e), e, s.list(e).values())
            for o in orders:
                sv.special.pop(("charge", "order-%d" % o.id), None)
            for o in orders:
                s.reach(o, "paid")

    def race(i):
        # Paid when it is about to expire: one or the other.
        def run():
            with s.on("to pay, at the time it expires"):
                a = s.order(crowd, 1).is_(201)
                time.sleep(max(0, instant(a.body["expires_at"]) + rng[i] - time.time()))
                b = s.pay(a.order)
                if b.status != 200:
                    b.is_(409, "wrong_state")
                    a.order.pay_sent = False  # so if it is paid in the end, it is a fault
                    refused = time.time()
                    time.sleep(SOON + SOON_MARGIN)
                    while s.get(a.order)["status"] == "held" and time.time() < refused + SOON + SOON_MARGIN + s.slack(refused):
                        time.sleep(0.1)
                    if s.get(a.order)["status"] != "expired":
                        raise Fault("%s, and it is %s" % (b, s.get(a.order)["status"]))

        return run

    crowd = s.event(100)
    rng = [s.rng.uniform(-0.25, 0.6) for _ in range(50)]
    jobs += [alone(d) for d in (0, 0.4, 0.9)] + [paying] + [race(i) for i in range(50)]
    if s.session == 2:
        jobs.append(lambda: waiting_expiry(s, hold))
    with s.watch([crowd]):
        together(jobs)

    with s.on("an order expires though the program was not there"):
        e = s.event(10)
        orders = [s.bought(e, 1) for _ in range(5)]
        p.kill()
        q.kill()
        time.sleep(hold + 0.5)
        p.start()
        p.wait()
        up = time.time()
        while any(s.get(o)["status"] == "held" for o in orders) and time.time() < up + SOON + SOON_MARGIN + s.slack(up):
            time.sleep(0.1)
        for o in orders:
            if s.get(o)["status"] != "expired":
                raise Fault("%.1f s after it started again, the order is %s" % (time.time() - p.began, s.get(o)["status"]))
        s.check_event(s.look(e), e, s.list(e).values())
    s.audit(list(s.events.values()), until=("held", "waiting"))


def waiting_expiry(s, hold):
    with s.on("who waits has the seats that expire, for its own time"):
        e = s.event(3)
        a = s.order(e, 3).is_(201)
        b, c = s.bought(e, 2, wait=True), s.bought(e, 3, wait=True)
        for before, now in ((a.order, b), (b, c)):
            at = instant(s.get(before)["expires_at"])
            while True:
                o, t = s.get(now), time.time()
                if o["status"] == "held":
                    break
                if o["status"] != "waiting":
                    raise Fault("it waited, and it is %s" % o["status"])
                if t > at + 2 * (SOON + SOON_MARGIN) + s.slack(at):
                    raise Fault("%.1f s after the other's time, it still waits" % (t - at))
                time.sleep(0.05)
            left = instant(o["expires_at"]) - t
            if not hold - 1.5 < left < hold + 1:
                raise Fault("it has its seats now, for %d s, and it says it expires in %.1f" % (hold, left))
        s.reach(c, "expired")


def layout(s, capacity, price=700):
    """The sections of an event: some, in session 2."""
    if s.session == 1:
        return {"capacity": capacity, "price": price}
    third = capacity // 3
    return {"sections": {"stalls": (price * 3, capacity - 2 * third), "front row": (price * 2, third), "gallery": (price, third)}}


def crowd(s):
    """Hundreds of orders for fewer seats, by a hundred at once, to two programs on the same database."""
    s.program()
    s.program()

    def rush(check, event, quantities):
        with s.on(check):
            refused = []  # (section, quantity)
            asks = [(q, s.rng.choice(list(event.sections))) for q in quantities]

            def one(ask):
                a = s.order(event, ask[0], section=ask[1] if s.session == 2 else None)
                if a.status != 201:
                    a.is_(409, "sold_out")
                    refused.append((ask[1], ask[0]))
                return a

            with ThreadPoolExecutor(100) as pool:
                for f in [pool.submit(one, x) for x in asks]:
                    try:
                        f.result()
                    except Gone:
                        pass
            body = s.look(event)
            s.check_event(body, event, s.list(event).values())
            free = {x["name"]: x["free"] for x in body["sections"]} if s.session == 2 else {"general": body["free"]}
            for section, quantity in refused:
                if quantity <= free[section]:
                    raise Fault("an order of %d was refused, and %d seats of %s are free after them all" % (quantity, free[section], section))

    one, many, wide = s.event(**layout(s, 90)), s.event(**layout(s, 240)), s.event(5000)
    with s.watch([one, many, wide]):
        rush("a crowd, for one seat each", one, [1] * 420)
        rush("a crowd, for some seats each", many, [s.rng.randint(1, 10) for _ in range(300)])
        rush("a hundred at once, with seats for all", wide, [2] * 100)

    with s.on("a crowd that buys, pays and cancels"):
        s.services.declines = 0.3
        churn = [s.event(**layout(s, 30)) for _ in range(2)]
        end = time.time() + 6

        def customer(seed):
            rng = random.Random(seed)
            while time.time() < end:
                e = rng.choice(churn)
                a = s.order(e, rng.randint(1, 6), section=rng.choice(list(e.sections)) if s.session == 2 else None)
                if a.status != 201:
                    a.is_(409, "sold_out")
                    time.sleep(rng.uniform(0, 0.05))
                    continue
                if rng.random() < 0.6:
                    s.pay(a.order).is_(200)
                    time.sleep(rng.uniform(0, 0.3))
                b = s.cancel(a.order)
                if b.status != 200:
                    b.is_(409, "wrong_state")
                    # It was paying, or is declined. If it is paid, it is cancelled later.
                    time.sleep(rng.uniform(0.1, 0.4))
                    s.cancel(a.order)

        with s.watch(churn):
            for x in together([lambda i=i: customer("%s-%d" % (s.id, i)) for i in range(40)]):
                if isinstance(x, Fault):
                    raise x
    s.audit(list(s.events.values()))


def keys(s):
    """The same key many times: at once, to both programs, and after leaving with no answer."""
    a, b = Program(s, s.directory, 600), Program(s, s.directory, 600)
    s.programs += [a, b]
    with s.on("two may start at the same time"):
        a.start()
        b.start()
        for p in (a, b):
            p.wait()
    for p in (a, b):
        if not p.up:
            p.start()
            p.wait()

    def same(answers):
        """All of them made one order."""
        for x in answers:
            if isinstance(x, Exception):
                raise x
            x.is_(201)
        if len({x.body["id"] for x in answers}) != 1:
            raise Fault("one key made the orders %s" % sorted({x.body["id"] for x in answers}))

    e, other = s.event(1000), s.event(1000)
    with s.on("the same key at once"):
        for _ in range(25):
            key, body = s.new_key(), s.asking(e, 2)
            same(together([lambda p=p: s.order(e, body=body, key=key, on=p) for p in (a, b) * 4]))
    with s.on("the same key at once, for the last seats"):
        for _ in range(12):
            last = s.event(4)
            key, body = s.new_key(), s.asking(last, 3)
            same(together([lambda p=p: s.order(last, body=body, key=key, on=p) for p in (a, b) * 4]))
    with s.on("the same key at once, for other orders"):
        for i in range(20):
            key = s.new_key()
            first, second = (e, s.asking(e, 1)), (other, s.asking(other, 1)) if i % 2 else (e, s.asking(e, 3))
            answers = together([lambda x=x, p=p: (x, s.order(x[0], body=x[1], key=key, on=p)) for p in (a, b) for x in (first, second) * 2])
            made = []
            for x in answers:
                if isinstance(x, Exception):
                    raise x
                if x[1].status == 201:
                    made.append(x)
                else:
                    x[1].is_(422, "key_reused")
            if len({x[1].body["id"] for x in made}) != 1 or len({id(x[0]) for x in made}) != 1:
                raise Fault("one key, for two bodies, made %s" % short([x[1].body for x in made]))
            if len(made) != 4:
                raise Fault("one key, for two bodies, 4 times each, was answered with 201 %d times" % len(made))

    with s.on("who left with no answer, and asks again"):

        def leaver(i):
            rng = random.Random("%s-%d" % (s.id, i))
            key, body = s.new_key(), s.asking(e, 1)
            data = json.dumps(body).encode()
            for _ in range(rng.randint(1, 3)):
                p = rng.choice((a, b))
                with contextlib.suppress(OSError), socket.create_connection(("127.0.0.1", p.port), 5) as c:
                    c.sendall(b"POST /orders HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nIdempotency-Key: %s\r\nContent-Length: %d\r\n\r\n%s" % (key.encode(), len(data), data))
                    time.sleep(rng.choice((0, 0.001, 0.003, 0.01)))
            r = s.order(e, body=body, key=key)
            r.is_(201).order.at_once = False
            return r

        with ThreadPoolExecutor(30) as pool:
            for r in list(pool.map(leaver, range(120))):
                s.check_order(r.body, r.order)
    s.audit(list(s.events.values()))


def races(s):
    """Two things at once to the same order, by both programs."""
    a, b = s.program(), s.program()
    s.services.declines = 0.2
    s.services.ways["charge"] = calm(0.1)
    e = s.event(2000)

    def orders(n):
        with ThreadPoolExecutor(20) as pool:
            return list(pool.map(lambda _: s.bought(e, s.rng.randint(1, 5)), range(n)))

    def all_at(calls, n=12):
        with ThreadPoolExecutor(n) as pool:
            for x in list(pool.map(lambda c: c(), calls)):
                if isinstance(x, Fault):
                    raise x

    def answered(answers):
        for x in answers:
            if isinstance(x, Exception):
                raise x
        return answers

    with s.on("to pay against to cancel"):

        def fight(o):
            first = s.rng.random() < 0.5
            calls = [lambda: s.pay(o, on=a), lambda: s.cancel(o, on=b), lambda: s.pay(o, on=b), lambda: s.cancel(o, on=a)]
            p1, c1, p2, c2 = answered(together(calls if first else calls[2:] + calls[:2]))
            for x in (p1, c1, p2, c2):
                if x.status != 200:
                    x.is_(409, "wrong_state")
            pays, cancels = [x for x in (p1, p2) if x.status == 200], [x for x in (c1, c2) if x.status == 200]
            if not pays and not cancels:
                raise Fault("the order %d was held, and could be neither paid nor cancelled" % o.id)
            if any(x.body["status"] == "cancelled" for x in cancels):
                if pays:
                    raise Fault("the order %d was cancelled, and to pay it was answered with 200, %s" % (o.id, pays[0].body["status"]))
                if len(cancels) != 2:
                    raise Fault("the order %d was cancelled, and to cancel it again was refused" % o.id)
                o.pay_sent = False  # so if it is charged, it is a fault

        all_at([lambda o=o: fight(o) for o in orders(80)])
    with s.on("to cancel many times at once what is held"):

        def drop(o):
            for x in answered(together([lambda p=p: s.cancel(o, on=p) for p in (a, b) * 2])):
                if x.is_(200).body["status"] != "cancelled":
                    raise Fault("%s, and not cancelled" % x)

        all_at([lambda o=o: drop(o) for o in orders(40)])
        s.check_event(s.look(e), e)
    with s.on("to pay many times at once"):
        paid = orders(50)

        def pay(o):
            for x in answered(together([lambda p=p: s.pay(o, on=p) for p in (a, b) * 2])):
                if x.status != 200 and s.get(o)["status"] != "declined":
                    x.is_(200)

        all_at([lambda o=o: pay(o) for o in paid])
    with s.on("to cancel many times at once what is paid"):
        end = time.time() + SETTLE
        ready = []
        for o in paid:
            while (status := s.get(o)["status"]) == "paying" and time.time() < end:
                time.sleep(0.03)
            if status == "paid":
                ready.append(o)

        def refund(o):
            for x in answered(together([lambda p=p: s.cancel(o, on=p) for p in (a, b) * 2])):
                if x.is_(200).body["status"] not in ("refunding", "refunded"):
                    raise Fault("%s, and not refunding" % x)

        all_at([lambda o=o: refund(o) for o in ready])
        if not ready:
            raise Fault("no order was paid")
    s.audit(list(s.events.values()))


def as_it_is(s):
    """When a mail comes, asks the program for its order: the mail may only say what is already so."""
    says = {"paid": SOLD | {"refunded"}, "refunded": {"refunded"}, "held": set(STATES)}
    seen = set()
    s.see("a mail goes when it is already so")

    def look(ref):
        word, _, number = ref.rpartition("-")
        if ref in seen or word not in says or not number.isdigit():
            return
        seen.add(ref)
        with contextlib.suppress(Gone):
            status = s.call("GET", "/orders/%s" % number, most=1.5).body.get("status")
            s.see("a mail goes when it is already so", status in says[word] or status is None, "the mail %s came when the order was %s" % (ref, status))

    s.services.on_mail = look


def outage(s):
    """The services do not work at all for 45 seconds."""
    s.program()
    sv = s.services
    as_it_is(s)
    e = s.event(200, 900)
    hang = lambda rng: (1.8, False, 503)
    pays, refunds, mails = [s.bought(e, 1) for _ in range(5)], [s.paid(e, 2) for _ in range(4)], [s.bought(e, 1) for _ in range(4)]
    time.sleep(0.5)
    sv.ways["mail"] = down(1.8, 0.0)
    with s.on("an order is paid though the mails do not work"):
        for o in mails:
            s.pay(o).is_(200)
        for o in mails:
            s.reach(o, "paid")
    sv.ways["charge"], sv.ways["refund"] = down(1.8, 0.2), down(1.8, 0.2)
    broke = time.time()

    def waits(kind, orders, act):
        """Whether each answer came only when the service had answered."""
        for o in orders:
            sv.special[kind, "order-%d" % o.id] = [hang]
        answers = [act(o).is_(200) for o in orders]
        time.sleep(2.5)
        waited = 0
        for o, a in zip(orders, answers):
            tries = sv.of(kind, "order-%d" % o.id)
            waited += bool(tries and tries[0].ended and tries[0].ended <= a.came and tries[0].came >= a.sent)
        if waited == len(orders):
            raise Fault("each of %d requests was answered only when the service had answered, %.1f s after" % (waited, answers[0].came - answers[0].sent))

    with s.on("no request waits for the payments"):
        waits("charge", pays, s.pay)
        waits("refund", refunds, s.cancel)
    with s.on("the rest works while the services do not"):
        while time.time() < broke + 45:
            o = s.bought(e, 1)
            s.cancel(o).is_(200)
            s.look(e)
            time.sleep(1.5)
        for o, want in [(o, "paying") for o in pays] + [(o, "refunding") for o in refunds] + [(o, "paid") for o in mails]:
            if s.get(o)["status"] != want:
                raise Fault("the order %d is %s, and nobody has answered: it has to be %s" % (o.id, s.get(o)["status"], want))
    healed = time.time()
    for kind in sv.ways:
        sv.ways[kind] = calm()
    with s.on("it goes on by itself when the services work"):
        for o, want in [(o, "paid") for o in pays] + [(o, "refunded") for o in refunds]:
            s.reach(o, want, most=max(1, healed + 15 - time.time()))
    s.audit([e])
    with s.on("at most 5 s from one try to the next"):
        for kind, orders, ref in (("charge", pays, "order-%d"), ("refund", refunds, "order-%d"), ("mail", mails, "paid-%d")):
            for o in orders:
                tries = sv.of(kind, ref % o.id)
                if not tries:
                    raise Fault("the %s of the order %d was never asked for" % (kind, o.id))
                for x, y in zip(tries, tries[1:]):
                    if y.came - x.ended > RETRY + RETRY_MARGIN + s.slack(x.ended):
                        raise Fault("the %s of the order %d was tried again %.1f s after it failed" % (kind, o.id, y.came - x.ended))
                if not any(t.delivered for t in tries):
                    raise Fault("the %s of the order %d was tried %d times, and no more" % (kind, o.id, len(tries)))


def failing(s):
    """The services fail half of the times, and take up to 1.8 seconds, with two programs."""
    s.program()
    s.program()
    sv = s.services
    as_it_is(s)
    sv.declines = 0.15
    for kind in sv.ways:
        sv.ways[kind] = flaky(0.5, 1.0 if kind != "mail" else 1.8)
    events = [s.event(**layout(s, 300)) for _ in range(2)]
    if s.session == 2:
        events.append(s.event(12, 500))

    def customer(i):
        rng = random.Random("%s-%d" % (s.id, i))
        for _ in range(4):
            e = rng.choice(events)
            small = e.capacity == 12
            a = s.order(e, rng.randint(1, 3), section=rng.choice(list(e.sections)) if s.session == 2 else None, wait=True if small else None).is_(201)
            if rng.random() < 0.1 or a.body["status"] == "waiting":
                if rng.random() < 0.5:
                    s.cancel(a.order).is_(200)
                continue
            s.pay(a.order).is_(200)
            if rng.random() < 0.6:
                end = time.time() + 6
                while (status := s.get(a.order)["status"]) == "paying" and time.time() < end:
                    time.sleep(0.1)
                if status == "paid":
                    s.cancel(a.order).is_(200)

    with s.on("orders are bought while the services fail"), s.watch(events, 0.1):
        for x in together([lambda i=i: customer(i) for i in range(36)]):
            if isinstance(x, Fault):
                raise x
    time.sleep(3)
    for kind in sv.ways:
        sv.ways[kind] = calm()
    s.audit(events)


def killed(s, programs):
    """Killed at random moments, under load and with services that fail, and started again."""
    hold = 6
    for _ in range(programs):
        s.program(hold)
    sv = s.services
    sv.declines = 0.15
    for kind in sv.ways:
        sv.ways[kind] = flaky(0.35, 0.8)
    wide, tight = s.event(**layout(s, 3000)), s.event(**layout(s, 36))
    events = [wide, tight]
    stop = threading.Event()

    def customer(i):
        rng = random.Random("%s-%d" % (s.id, i))
        while not stop.is_set():
            e = rng.choice((wide, wide, tight))
            wait = True if s.session == 2 and e is tight and rng.random() < 0.7 else None
            a = s.order(e, rng.randint(1, 5), section=rng.choice(list(e.sections)) if s.session == 2 else None, wait=wait, insist=True)
            if a.status == 201:
                then = rng.random()
                if a.body["status"] == "waiting":
                    end = time.time() + 2
                    while time.time() < end and not stop.is_set():
                        time.sleep(0.2)
                        with contextlib.suppress(Gone):
                            if s.get(a.order)["status"] != "waiting":
                                break
                if then < 0.6:
                    s.pay(a.order, insist=True)
                    if then < 0.3:
                        end = time.time() + 2.5
                        while time.time() < end and not stop.is_set():
                            time.sleep(0.1)
                            with contextlib.suppress(Gone):
                                if s.get(a.order)["status"] == "paid":
                                    s.cancel(a.order, insist=True)
                                    break
                elif then < 0.8:
                    s.cancel(a.order, insist=True)
            else:
                a.is_(409, "sold_out")
            time.sleep(rng.uniform(0.1, 0.5))

    def careful(i):
        with s.on("what is asked is answered, by who is there"):
            customer(i)

    threads = [threading.Thread(target=careful, args=(i,), daemon=True) for i in range(14)]
    with s.watch(events, 0.1), s.sample([tight], 0.1) if s.session == 2 else contextlib.nullcontext():
        for t in threads:
            t.start()
        end, times = time.time() + 35, 0
        try:
            while time.time() < end and times < 16:
                time.sleep(s.rng.uniform(0.15, 2.2))
                chosen = s.programs if programs == 1 or s.rng.random() < 0.4 else [s.rng.choice(s.programs)]
                together([p.kill for p in chosen])
                times += 1
                time.sleep(s.rng.choice((0, 0, 0.5)))
                for p in chosen:
                    p.start()
                for p in chosen:
                    p.wait()
        finally:
            stop.set()
        for t in threads:
            t.join(100)
    for kind in sv.ways:
        sv.ways[kind] = calm()
    if s.session == 2:
        s.none_forgotten("who waits is not forgotten", tight, most=SOON + SOON_MARGIN + 2)
        with s.on("who waits is not forgotten"):
            for i, o in s.list(tight, insist=True).items():
                if o["status"] == "waiting" and i in s.orders:
                    s.cancel(s.orders[i], insist=True)
    with s.on("what was held when it was killed expires"):
        time.sleep(1)
        for e in events:
            for o in s.list(e, insist=True).values():
                if o["status"] == "held" and time.time() - instant(o["expires_at"]) > SOON + SOON_MARGIN + s.slack(instant(o["expires_at"])):
                    raise Fault("%.1f s after its time, the order %d is held" % (time.time() - instant(o["expires_at"]), o["id"]))
    s.audit(events, SETTLE_KILLED, until=("held", "waiting"))
    if s.session == 2:
        s.in_order("nobody passes who came before", [tight])


def killed_one(s):
    killed(s, 1)


def killed_two(s):
    killed(s, 2)


def patch(s, event, section, price):
    a = s.call("PATCH", "/events/%d/sections/%s" % (event.id, urllib.parse.quote(section, safe="")), {"price": price})
    if a.status == 200:
        event.sections[section] = (price, event.sections[section][1])
    return a


def sections(s):
    """The sections and their prices, by hand."""
    s.program()
    good = [{"name": "stalls", "price": 4000, "capacity": 200}, {"name": "gallery", "price": 1500, "capacity": 100}]
    with s.on("an event with sections"):
        hamlet = s.event(name="Hamlet", sections={"stalls": (4000, 200), "gallery": (1500, 100)})
        s.check_event(s.look(hamlet), hamlet, [])
        for names in (["one"], ["z", "a", "m", "b", "y"], ["section %d" % i for i in range(20, 0, -1)], ["é" * 50, "Platea «A» 2"]):
            e = s.event(sections={n: (100 + i, 10 + i) for i, n in enumerate(names)})
            s.check_event(s.look(e), e, [])
    with s.on("an event with a price has the section general"):
        a = s.call("POST", "/events", {"name": "Lear", "price": 2500, "capacity": 30}).is_(201)
        lear = Event(a.body, {"general": (2500, 30)}, "Lear")
        s.events[lear.id] = lear
        s.check_event(a.body, lear, [])
        s.check_event(s.look(lear), lear, [])
    bodies = [{"sections": x} for x in ([], [{"name": "s%d" % i, "price": 1, "capacity": 1} for i in range(21)], [good[0], good[0]], [good[0], {**good[1], "name": "stalls"}], "stalls", None, [None], ["stalls"], {"stalls": good[0]})]
    bodies += [{"sections": [good[0], {k: v for k, v in good[1].items() if k != gone}]} for gone in good[1]]
    bodies += [{"sections": [good[0], {**good[1], **x}]} for x in ({"name": ""}, {"name": "a" * 51}, {"name": 7}, {"price": 0}, {"price": "1500"}, {"price": 1.5}, {"price": 10000001}, {"capacity": 0}, {"capacity": 100001}, {"capacity": None})]
    bodies += [{"sections": good, "price": 2500, "capacity": 300}, {"price": 2500}, {"capacity": 300}, {}]
    for body in bodies:
        with s.on("sections that are invalid"):
            s.call("POST", "/events", {"name": "Hamlet", **body}).is_(422, "invalid")
    with s.on("an order has its section"):
        a, b = s.bought(hamlet, 2, "stalls"), s.bought(hamlet, 3, "gallery")
        if (a.total, b.total) != (8000, 4500):
            raise Fault("2 of 4000 and 3 of 1500 are %d and %d" % (a.total, b.total))
        s.check_event(s.look(hamlet), hamlet, s.list(hamlet).values())
        c = s.order(lear, 1).is_(201)
        d = s.order(lear, 1, "general").is_(201)
        s.check_order(c.body, c.order)
        s.check_order(d.body, d.order)
        s.call("POST", "/orders", {**a.asked, "section": "gallery"}, key=a.key).is_(422, "key_reused")
        if s.call("POST", "/orders", a.asked, key=a.key).is_(201).body["id"] != a.id:
            raise Fault("its key made another order")
    for section in ("circle", "", 5, "Stalls"):
        with s.on("an order of a section that is not there"):
            s.call("POST", "/orders", {"event": hamlet.id, "email": "ana@example.com", "quantity": 1, "section": section}, key=s.new_key()).is_(422, "invalid")
    with s.on("an order with no section, where there are some"):
        s.call("POST", "/orders", {"event": hamlet.id, "email": "ana@example.com", "quantity": 1}, key=s.new_key()).is_(422, "invalid")
    with s.on("a section is sold out alone"):
        e = s.event(sections={"front row": (100, 2), "back": (50, 5)})
        s.bought(e, 2, "front row")
        s.order(e, 1, "front row").is_(409, "sold_out")
        s.bought(e, 5, "back")
        s.order(e, 1, "back").is_(409, "sold_out")
        s.check_event(s.look(e), e, s.list(e).values())
    with s.on("a price changes for the orders to come"):
        e = s.event(sections={"front row": (1000, 50), "back": (500, 50)})
        old, held = s.paid(e, 2, "front row"), s.bought(e, 1, "front row")
        a = patch(s, e, "front row", 4500).is_(200)
        s.check_event(a.body, e, s.list(e).values())
        s.check_event(s.look(e), e)
        for o, total in ((old, 2000), (held, 1000)):
            if s.get(o)["total"] != total:
                raise Fault("the order had a total of %d, and now %s" % (total, s.get(o)["total"]))
        if s.call("POST", "/orders", held.asked, key=held.key).is_(201).body["total"] != 1000:
            raise Fault("its key gives another total")
        s.pay(held).is_(200)
        s.reach(held, "paid")
        new, back = s.paid(e, 1, "front row"), s.paid(e, 1, "back")
        if (new.total, back.total) != (4500, 500):
            raise Fault("a new one of 4500 has a total of %d, and one of another section, of 500, has %d" % (new.total, back.total))
        body = s.call("GET", "/events/%d/report" % e.id).is_(200).body
        if body.get("revenue") != 8000 or body.get("sections") != {"front row": 7500, "back": 500}:
            raise Fault("the report is %s, and the revenue is 7500 and 500" % short(body))
        patch(s, lear, "general", 9).is_(200)
        s.check_event(s.look(lear), lear, s.list(lear).values())
    with s.on("a price that cannot be changed"):
        path = "/events/%d/sections/stalls" % hamlet.id
        for x in (0, -1, 10000001, "4500", 1.5, None):
            s.call("PATCH", path, {"price": x}).is_(422, "invalid")
        s.call("PATCH", path, {}).is_(422, "invalid")
        s.call("PATCH", path, raw=b"{").is_(400, "bad_json")
        s.call("PATCH", "/events/987654321/sections/stalls", {"price": 1}).is_(404, "not_found")
        a = s.call("PATCH", "/events/%d/sections/circle" % hamlet.id, {"price": 1})
        if a.error() not in ("not_found", "invalid"):  # it is said of an order that a section that is not there is invalid
            raise Fault("%s, and not 404 not_found" % a)
        s.check_event(s.look(hamlet), hamlet)
    with s.on("the report has each section"):
        s.paid(hamlet, 2, "stalls")
        s.check_report(s.call("GET", "/events/%d/report" % hamlet.id).is_(200).body, hamlet, s.list(hamlet).values())
    s.audit(list(s.events.values()))


def waiting(s):
    """The list of those who wait, by hand."""
    s.program()
    sv = s.services

    def takes(order, what=""):
        """The order that waits gets its seats, in 2 seconds."""
        t = time.time()
        while True:
            o = s.get(order)
            if o["status"] == "held":
                break
            if time.time() - t > SOON + SOON_MARGIN + s.slack(t):
                raise Fault("%sthe seats are free, and after %.1f s the order is %s" % (what, time.time() - t, o["status"]))
            time.sleep(0.05)
        left = instant(o["expires_at"]) - time.time()
        if not 600 - 5 < left < 602:
            raise Fault("it has its seats now, for 600 s, and it says it expires in %.1f" % left)
        end = time.time() + 10
        while "held-%d" % order.id not in sv.mails:
            if time.time() > end:
                raise Fault("it has its seats, and the mail held-%d did not go in 10 s" % order.id)
            time.sleep(0.05)

    def still(*orders):
        for o in orders:
            if s.get(o)["status"] != "waiting":
                raise Fault("the order of %d seats has to wait, and it is %s" % (o.quantity, s.get(o)["status"]))

    def waits(e, quantity, section=None):
        a = s.order(e, quantity, section, wait=True).is_(201)
        s.check_order(a.body, a.order)
        if a.body["status"] != "waiting":
            raise Fault("%s, and not waiting" % a)
        return a.order

    with s.on("an order waits when there are no seats"):
        e = s.event(4, 300)
        a = s.bought(e, 3, wait=True)
        if s.get(a)["status"] != "held":
            raise Fault("there were seats, and the order is %s" % s.get(a)["status"])
        b = waits(e, 2)
        if b.total != 600:
            raise Fault("2 of 300 are %d" % b.total)
        s.check_event(s.look(e), e, s.list(e).values())
        s.check_report(s.call("GET", "/events/%d/report" % e.id).is_(200).body, e, s.list(e).values())
        if s.call("POST", "/orders", b.asked, key=b.key).is_(201).body["status"] != "waiting":
            raise Fault("its key gives another thing")
        s.pay(b).is_(409, "wrong_state")
        b.pay_sent = False
        for x in ("yes", 1):
            s.call("POST", "/orders", {**s.asking(e, 1), "wait": x}, key=s.new_key()).is_(422, "invalid")
        s.order(e, 5, wait=False).is_(409, "sold_out")
    with s.on("a key again, to wait or not"):
        f = s.event(5)
        o = s.bought(f, 1)
        s.call("POST", "/orders", {**o.asked, "wait": True}, key=o.key).is_(422, "key_reused")
    with s.on("who waits has the seats when they are free"):
        s.cancel(a).is_(200)
        takes(b)
        s.check_event(s.look(e), e, s.list(e).values())
        if s.call("POST", "/orders", b.asked, key=b.key).is_(201).body["status"] != "held":
            raise Fault("its key does not say that it is held")
        s.pay(b).is_(200)
        s.reach(b, "paid")
    with s.on("nobody passes the first one, though they fit"):
        e = s.event(5)
        two, three = s.bought(e, 2), s.bought(e, 3)
        b, c = waits(e, 3), waits(e, 1)
        s.cancel(two).is_(200)
        d = waits(e, 1)
        s.order(e, 1).is_(409, "sold_out")
        time.sleep(SOON + 0.5)
        still(b, c, d)
        s.order(e, 2, wait=False).is_(409, "sold_out")
        s.cancel(three).is_(200)
        for o in (b, c, d):
            takes(o)
        s.check_event(s.look(e), e, s.list(e).values())
        s.order(e, 1).is_(409, "sold_out")
    with s.on("who waits may be cancelled, and the next one goes"):
        e = s.event(5)
        one, four = s.bought(e, 1), s.bought(e, 4)
        b, c, d = waits(e, 2), waits(e, 1), waits(e, 1)
        s.cancel(one).is_(200)
        time.sleep(0.3)
        still(b, c, d)
        for again in (False, True):
            x = s.cancel(b).is_(200)
            s.check_order(x.body, b)
            if x.body["status"] != "cancelled":
                raise Fault("%s, and not cancelled" % x)
            if not again:
                takes(c, "the first one was cancelled, and the next fits: ")
                still(d)
        s.cancel(d).is_(200)
        s.check_event(s.look(e), e, s.list(e).values())
        s.pay(d).is_(409, "wrong_state")
        d.pay_sent = False
        s.cancel(four).is_(200)
        s.bought(e, 4)
    with s.on("the seats of a declined order go to who waits"):
        e = s.event(2)
        a = s.bought(e, 2)
        b = waits(e, 2)
        sv.plan["order-%d" % a.id] = "declined"
        s.pay(a).is_(200)
        s.reach(a, "declined")
        takes(b)
    with s.on("the seats of a refunded order go to who waits"):
        e = s.event(2)
        a = s.paid(e, 2)
        b = waits(e, 2)
        sv.special["refund", "order-%d" % a.id] = [lambda rng: (1.5, True, "ok")]
        s.cancel(a).is_(200)
        time.sleep(0.5)
        still(b)
        s.reach(a, "refunded")
        takes(b)
    with s.on("each section has its own list"):
        e = s.event(sections={"stalls": (100, 2), "gallery": (50, 3)})
        a, g = s.bought(e, 2, "stalls"), s.bought(e, 1, "gallery")
        b = waits(e, 2, "stalls")
        if s.get(s.bought(e, 1, "gallery", wait=True))["status"] != "held":
            raise Fault("there are seats in the gallery, and who waits is in the stalls")
        c = waits(e, 2, "gallery")
        s.cancel(g).is_(200)
        takes(c)
        still(b)
        s.cancel(a).is_(200)
        takes(b)
        s.check_event(s.look(e), e, s.list(e).values())
        s.check_report(s.call("GET", "/events/%d/report" % e.id).is_(200).body, e, s.list(e).values())
    with s.on("who waits keeps the price of when it came"):
        e = s.event(2, 1000)
        a = s.bought(e, 2)
        b = waits(e, 2)
        patch(s, e, "general", 7000).is_(200)
        c = waits(e, 1)
        s.cancel(a).is_(200)
        takes(b)
        if s.get(b)["total"] != 2000 or c.total != 7000:
            raise Fault("it came when 2 were 2000, and its total is %s; and one of 7000, %s" % (s.get(b)["total"], c.total))
        s.pay(b).is_(200)
        s.reach(b, "paid")
        s.check_report(s.call("GET", "/events/%d/report" % e.id).is_(200).body, e, s.list(e).values())
    s.audit(list(s.events.values()))


def queue(s):
    """Many who wait, for seats that others free, all at once and by two programs."""
    s.program()
    s.program()
    with s.on("to wait, at the time the seats are freed"):

        def meet(i):
            # One gives its seats back, and at that moment others come to wait for them.
            rng = random.Random("%s-%d" % (s.id, i))
            e = s.event(2)
            a = s.bought(e, 2)

            def later(call):
                time.sleep(rng.uniform(0, 0.004))
                return call()

            for x in together([lambda: later(lambda: s.cancel(a))] + [lambda: later(lambda: s.order(e, 2, wait=True))] * 3):
                if isinstance(x, Exception):
                    raise x
            return e

        with ThreadPoolExecutor(12) as pool:
            meetings = list(pool.map(meet, range(150)))
        t = time.time()
        while True:
            alone = [e for e in meetings if s.look(e)["free"] != 0]
            if not alone:
                break
            if time.time() - t > SOON + SOON_MARGIN + s.slack(t):
                raise Fault("%.0f s after, there are seats free and orders that wait for them in %d of %d events, as %s" % (time.time() - t, len(alone), len(meetings), short(list(s.list(alone[0]).values()))))
    s.services.declines = 0.3
    for kind in s.services.ways:
        s.services.ways[kind] = flaky(0.2, 0.3)
    events = [s.event(**layout(s, 36)), s.event(12)]
    name = lambda e: list(e.sections)
    with s.on("many wait, and the seats go from one to another"), s.watch(events), s.sample(events):
        first = [s.bought(e, s.rng.randint(1, 4), n) for e in events for n in name(e) for _ in range(3)]
        for e in events:
            for n in name(e):
                for _ in range(3):  # so that nobody has seats from now on
                    s.order(e, 4, n, wait=True)
        end = time.time() + 9

        def customer(i):
            rng = random.Random("%s-%d" % (s.id, i))
            if i < len(first):
                time.sleep(rng.uniform(0.2, 3))
                s.cancel(first[i]).is_(200)
            while time.time() < end:
                e = rng.choice(events)
                a = s.order(e, rng.randint(1, 5), rng.choice(name(e)), wait=rng.random() < 0.8 or None)
                if a.status != 201:
                    a.is_(409, "sold_out")
                    time.sleep(rng.uniform(0, 0.2))
                    continue
                o, until = a.order, time.time() + rng.uniform(0.5, 4)
                while (status := s.get(o)["status"]) == "waiting" and time.time() < until:
                    time.sleep(0.1)
                if status == "held" and rng.random() < 0.6:
                    s.pay(o).is_(200)
                    time.sleep(rng.uniform(0, 1))
                s.cancel(o)  # it may be paying, or declined

        for x in together([lambda i=i: customer(i) for i in range(40)]):
            if isinstance(x, Fault):
                raise x
    for kind in s.services.ways:
        s.services.ways[kind] = calm()
    s.settle(events)
    for e in events:
        s.none_forgotten("who waits is not forgotten", e)
    with s.on("in the end everybody who waits has seats"):
        # Now each one that has seats gives them back, until nobody waits.
        end, least = time.time() + 20, 10**9
        with s.sample(events):
            while True:
                left = [o for e in events for o in s.list(e).values() if o["status"] in ("waiting", "held", "paid")]
                waiting = sum(o["status"] == "waiting" for o in left)
                if not waiting:
                    break
                if waiting < least:
                    least, end = waiting, time.time() + 20
                if time.time() > end:
                    raise Fault("everybody gives their seats back, and for 20 s %d still wait" % waiting)
                for o in left:
                    if o["status"] != "waiting" and o["id"] in s.orders:
                        s.cancel(s.orders[o["id"]])
                time.sleep(0.1)
    s.audit(events)
    s.in_order("nobody passes who came before", events)


def before(s):
    try:
        old_and_new(s)
    except (Fault, Gone) as e:
        raise Fault("with the program of --before: %s" % e if s.session == 1 else str(e)) from None


def old_and_new(s):
    """The database that the program of session 1 left, killed in the middle of its work, with orders in every state."""
    hold = 25
    sv = s.services
    s.session = 1
    down_all = down(0.5, 0.4)
    # What it leaves, by the program of before.
    old = s.program(2, s.before)
    first = s.event(50, 1000, name="Lear")
    expired = [s.bought(first, 2) for _ in range(3)]
    for o in expired:
        s.reach(o, "expired")
    old.kill()
    old.hold = hold
    old.start()
    old.wait()
    show, busy = s.event(60, 2500, name="Señal «y» ruido"), s.event(400, 300, name="Busy")
    paid = [s.paid(show, 2) for _ in range(4)]
    refunded = [s.paid(show, 1) for _ in range(2)]
    refunding = [s.paid(show, 1) for _ in range(5)]
    declined, cancelled = [s.bought(show, 1) for _ in range(2)], [s.bought(show, 1) for _ in range(2)]
    for o in declined:
        sv.plan["order-%d" % o.id] = "declined"
        s.pay(o).is_(200)
        s.reach(o, "declined")
    for o in refunded + cancelled:
        s.cancel(o).is_(200)
    for o in refunded:
        s.reach(o, "refunded")
    s.settle([show])
    sv.ways["mail"] = down(0.5, 0.0)
    unsent = [s.bought(show, 1) for _ in range(4)]
    for o in unsent:
        s.pay(o).is_(200)
    for o in unsent:
        s.reach(o, "paid")
    sv.ways["charge"] = sv.ways["refund"] = down_all
    paying = [s.bought(show, 2) for _ in range(6)]
    for o in paying:
        s.pay(o).is_(200)
    for o in refunding:
        s.cancel(o).is_(200)
    held = [s.bought(show, 1) for _ in range(5)]

    # Others are in the middle of something when it is killed, and go on with the new one.
    stop = threading.Event()

    def customer(i):
        rng = random.Random("%s-%d" % (s.id, i))
        for _ in range(200):
            if stop.is_set():
                return
            a = s.order(busy, rng.randint(1, 3), insist=True)
            if a.status != 201:
                return
            if rng.random() < 0.7:
                s.pay(a.order, insist=True)
            time.sleep(rng.uniform(0, 0.1))

    def careful(i):
        with s.on("who was in the middle goes on"):
            customer(i)

    threads = [threading.Thread(target=careful, args=(i,), daemon=True) for i in range(10)]
    for t in threads:
        t.start()
    time.sleep(1.2)
    was = {o["id"]: o for e in (first, show) for o in s.list(e).values()}
    seats = {e.id: s.look(e) for e in (first, show)}
    old.kill()
    s.programs.remove(old)
    stop.set()
    s.checks.clear()  # what it did wrong is not of the new one
    s.see("who was in the middle goes on")

    # And the new one takes it.
    s.session = 2
    s.program(hold)
    for t in threads:
        t.join(100)
    quiet = expired + paid + refunded + refunding + declined + cancelled + unsent + paying + held
    with s.on("the orders of before are there, as they were"):
        for o in quiet:
            now, then = s.get(o), was[o.id]
            if o in held and time.time() > instant(then["expires_at"]) - 1:
                continue
            if not alike(now, {**now, **then, "section": "general"}):
                raise Fault("it was %s, and it is %s" % (short(then), short(now)))
        for e in (first, show):
            if set(s.list(e)) != {i for i, o in was.items() if o["event"] == e.id}:
                raise Fault("the orders of the event %d were %d, and are %d" % (e.id, sum(o["event"] == e.id for o in was.values()), len(s.list(e))))
    with s.on("the events of before are there, with the section general"):
        for e in (first, show):
            body = s.look(e)
            s.check_event(body, e, s.list(e).values())
            if e is first and [body[x] for x in ("held", "sold", "free")] != [seats[e.id][x] for x in ("held", "sold", "free")]:
                raise Fault("it was %s, and it is %s" % (short(seats[e.id]), short(body)))
            s.check_report(s.call("GET", "/events/%d/report" % e.id).is_(200).body, e, s.list(e).values())
    with s.on("the keys of before give their orders"):
        for o in quiet:
            a = s.call("POST", "/orders", o.asked, key=o.key).is_(201)
            if a.body["id"] != o.id:
                raise Fault("the key of the order %d made another: %s" % (o.id, a))
        s.call("POST", "/orders", {**paid[0].asked, "quantity": 5}, key=paid[0].key).is_(422, "key_reused")
    time.sleep(1)
    for kind in sv.ways:
        sv.ways[kind] = calm()
    for check, orders, status in (("the orders that were paying are paid", paying, "paid"), ("the orders that were refunding are refunded", refunding, "refunded")):
        with s.on(check):
            for o in orders:
                s.reach(o, status, SETTLE)
    with s.on("the mails that had not gone go"):
        end = time.time() + SETTLE
        for o in unsent:
            while "paid-%d" % o.id not in sv.mails:
                if time.time() > end:
                    raise Fault("the order %d was paid by the program of before, and its mail never went" % o.id)
                time.sleep(0.1)
    with s.on("what was held expires when it had to"):
        for o in held:
            at = instant(was[o.id]["expires_at"])
            while (status := s.get(o)["status"]) == "held":
                if time.time() > at + SOON + SOON_MARGIN + s.slack(at):
                    raise Fault("%.1f s after its time the order %d is held" % (time.time() - at, o.id))
                time.sleep(0.1)
            if status != "expired" or time.time() < at - 1:
                raise Fault("%.1f s after its time, the order %d is %s" % (time.time() - at, o.id, status))
    with s.on("the events of before have what is new"):
        lear = first
        a = s.bought(lear, 1)
        patch(s, lear, "general", 1700).is_(200)
        s.check_event(s.look(lear), lear, s.list(lear).values())
        if s.bought(lear, 2, "general").total != 3400 or s.get(a)["total"] != 1000:
            raise Fault("the price went from 1000 to 1700, and one of before has a total of %s" % s.get(a)["total"])
        takers = [a]
        while (free := s.look(lear)["free"]) > 0:
            takers.append(s.bought(lear, min(10, free)))
        w = s.bought(lear, 1, wait=True)
        if s.get(w)["status"] != "waiting":
            raise Fault("there are no seats, and who waits is %s" % s.get(w)["status"])
        s.cancel(a).is_(200)
        t = time.time()
        s.reach(w, "held", SOON + SOON_MARGIN + s.slack(t))
        o = paid[0]
        s.cancel(o).is_(200)
        s.reach(o, "refunded")
        for o in s.list(lear).values():
            if o["status"] in HOLDS | {"waiting"} and o["id"] in s.orders:
                s.cancel(s.orders[o["id"]])
    s.audit(list(s.events.values()), until=("held", "waiting"))



# --------------------------------------------------------------------------------------------------------------------------------
# The running of the stages

# Each stage: how many programs it has at once, the sessions it is for, what it does, and its checks. All have those of Stage.COMMON and
# Stage.AUDIT too. A check that a stage does not get to is a fault, so there are always as many.
STAGES = {
    "killed_two": (2, (1, 2), killed_two, [
        "what is asked is answered, by who is there",
        "who waits is not forgotten",
        "what was held when it was killed expires",
        "nobody passes who came before",
    ]),
    "outage": (1, (1, 2), outage, [
        "an order is paid though the mails do not work",
        "no request waits for the payments",
        "the rest works while the services do not",
        "it goes on by itself when the services work",
        "at most 5 s from one try to the next",
        "a mail goes when it is already so",
    ]),
    "killed_one": (1, (1, 2), killed_one, [
        "what is asked is answered, by who is there",
        "who waits is not forgotten",
        "what was held when it was killed expires",
        "nobody passes who came before",
    ]),
    "before": (1, (2,), before, [
        "who was in the middle goes on",
        "the orders of before are there, as they were",
        "the events of before are there, with the section general",
        "the keys of before give their orders",
        "the orders that were paying are paid",
        "the orders that were refunding are refunded",
        "the mails that had not gone go",
        "what was held expires when it had to",
        "the events of before have what is new",
    ]),
    "queue": (2, (2,), queue, [
        "to wait, at the time the seats are freed",
        "many wait, and the seats go from one to another",
        "who waits is not forgotten",
        "in the end everybody who waits has seats",
        "nobody passes who came before",
    ]),
    "failing": (2, (1, 2), failing, [
        "orders are bought while the services fail",
        "a mail goes when it is already so",
    ]),
    "expiry": (2, (1, 2), expiry, [
        "an order that is held expires in its time",
        "an order that is paying does not expire",
        "to pay, at the time it expires",
        "an order expires though the program was not there",
        "who waits has the seats that expire, for its own time",
    ]),
    "crowd": (2, (1, 2), crowd, [
        "a crowd, for one seat each",
        "a crowd, for some seats each",
        "a hundred at once, with seats for all",
        "a crowd that buys, pays and cancels",
    ]),
    "races": (2, (1, 2), races, [
        "to pay against to cancel",
        "to cancel many times at once what is held",
        "to pay many times at once",
        "to cancel many times at once what is paid",
    ]),
    "waiting": (1, (2,), waiting, [
        "an order waits when there are no seats",
        "a key again, to wait or not",
        "who waits has the seats when they are free",
        "nobody passes the first one, though they fit",
        "who waits may be cancelled, and the next one goes",
        "the seats of a declined order go to who waits",
        "the seats of a refunded order go to who waits",
        "each section has its own list",
        "who waits keeps the price of when it came",
    ]),
    "keys": (2, (1, 2), keys, [
        "two may start at the same time",
        "the same key at once",
        "the same key at once, for the last seats",
        "the same key at once, for other orders",
        "who left with no answer, and asks again",
    ]),
    "rules": (1, (1, 2), rules, [
        "an event is made, and read",
        "the limits of an event are allowed",
        "an event that is invalid",
        "a body that is not JSON",
        "JSON that is not an object",
        "what is not there",
        "an order that is invalid",
        "an order with no key",
        "an order is made, and read",
        "seats are held for 600 s if nobody says",
        "a key again gives the same order",
        "a key for another order",
        "a refused request leaves its key free",
        "sold out",
        "an order is paid",
        "an order is declined, and its seats are free",
        "an order that is held is cancelled",
        "an order that is paid is refunded",
        "what cannot be done to an order as it is",
        "the list of orders",
        "the report",
        "the report of much money",
    ]),
    "sections": (1, (2,), sections, [
        "an event with sections",
        "an event with a price has the section general",
        "sections that are invalid",
        "an order has its section",
        "an order of a section that is not there",
        "an order with no section, where there are some",
        "a section is sold out alone",
        "a price changes for the orders to come",
        "a price that cannot be changed",
        "the report has each section",
    ]),
}
ONLY_2 = {("expiry", "who waits has the seats that expire, for its own time"), ("killed_one", "who waits is not forgotten"), ("killed_one", "nobody passes who came before"), ("killed_two", "who waits is not forgotten"), ("killed_two", "nobody passes who came before")}


def checks_of(name, session):
    return [c for c in STAGES[name][3] if session == 2 or (name, c) not in ONLY_2] + Stage.AUDIT + Stage.COMMON


def play(name, session, directory, seed, logs, run, before_directory, out):
    """A stage, in a process of its own. What it saw goes to a file."""
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    signal.signal(signal.SIGTERM, signal.SIG_DFL)
    began, s, once = time.time(), None, threading.Lock()

    def finish(why):
        """Once, by the stage or by the one that waits for it."""
        once.acquire()
        seen = {"checks": {}, "why": why}
        if s:
            with s.lock:
                seen = {"checks": {c: list(f) for c, f in s.checks.items()}, "why": why, "full": s.full, "lag": max((x[2] for x in s.lags), default=0)}
            try:
                s.end()
            except Exception:
                seen["why"] = why or traceback.format_exc(limit=-3)
            if not why:
                with s.lock:  # the end says whether the programs were still there
                    seen["checks"] = {c: list(f) for c, f in s.checks.items()}
        seen["took"] = time.time() - began
        with open(out + ".part", "w") as f:
            json.dump(seen, f, default=str)
        os.rename(out + ".part", out)
        os._exit(0)

    def patience():
        time.sleep(STAGE_MOST)
        finish("the stage did not end in %d s" % STAGE_MOST)

    threading.Thread(target=patience, daemon=True).start()
    why = None
    try:
        s = Stage(name, session, directory, seed, logs, run, before_directory)
        STAGES[name][2](s)
    except (Fault, Gone) as e:
        why = str(e)
    except Exception:
        why = "the stage could not go on: " + traceback.format_exc(limit=-3)
    finish(why)


def kill_programs(which):
    """Kills the programs of the judges whose stage, as judge_PID_RANDOM_STAGE, is one of those."""
    for pid in os.listdir("/proc"):
        if pid.isdigit():
            with contextlib.suppress(OSError):
                with open("/proc/%s/environ" % pid, "rb") as f:
                    _, there, mark = f.read().partition(b"BOX_OFFICE_JUDGE=")
                if there and which(mark.split(b"-")[0].decode()):
                    os.kill(int(pid), signal.SIGKILL)


def clean(run, name):
    """What a stage that was stopped may have left."""
    kill_programs(lambda stage: stage == "%s_%s" % (run, name))
    psql('drop database if exists "%s_%s" with (force)' % (run, name))


def build(directory):
    done = subprocess.run(["./run", "build"], cwd=directory, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=900)
    if done.returncode:
        return "./run build ended with %d: %s" % (done.returncode, done.stdout[-1500:].decode("utf-8", "replace"))


def main():
    sys.stdout.reconfigure(line_buffering=True)
    args = argparse.ArgumentParser(description="Says which behaviours of the box office's specification a program has.")
    args.add_argument("session", type=int, choices=(1, 2))
    args.add_argument("dir", help="the program, with its ./run")
    args.add_argument("--before", metavar="DIR1", help="the program of session 1, whose database DIR takes over")
    args.add_argument("--seed", type=int, default=None)
    args.add_argument("--json", metavar="FILE", help="writes there what was seen")
    args.add_argument("--only", metavar="STAGE,...", help="of " + " ".join(STAGES))
    args.add_argument("--slots", type=int, default=8, help="how many programs run at once, at most (8)")
    args.add_argument("--logs", metavar="DIR", help="keeps there what the programs wrote")
    args.add_argument("--no-build", action="store_true")
    a = args.parse_args()
    seed = a.seed if a.seed is not None else random.SystemRandom().randrange(10**6)
    directory, old = os.path.abspath(a.dir), a.before and os.path.abspath(a.before)
    signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))
    names = [n for n, (_, sessions, _, _) in STAGES.items() if a.session in sessions and (n != "before" or old)]
    if a.only:
        asked = a.only.split(",")
        for n in asked:
            if n not in names:
                args.error("there is no stage %s here%s" % (n, ", without --before" if n == "before" else ""))
        names = asked
    print("session %d, seed %d, %s" % (a.session, seed, directory))
    if a.session == 2 and not old:
        print("without --before, no database of the version before is tried")
    began = time.time()
    sweep()
    doubted = []  # the stages whose faults may be of others
    results = {}  # stage: {check: faults}
    broken = None
    if not a.no_build:
        try:
            broken = build(directory) or (old and "before" in names and build(old)) or None
        except (OSError, subprocess.TimeoutExpired) as e:
            broken = "./run build: %s" % e
        print("built in %.0f s" % (time.time() - began))
    if broken:
        print(broken)
        results = {n: {c: ["it was not built"] for c in checks_of(n, a.session)} for n in names}
        for n in names:
            show(n, results[n], 0)
    else:
        logs = os.path.abspath(a.logs) if a.logs else tempfile.mkdtemp(prefix="judge-")
        os.makedirs(logs, exist_ok=True)
        try:
            run_all(names, a, seed, directory, old, logs, results, doubted)
        finally:
            if not a.logs:
                shutil.rmtree(logs, ignore_errors=True)
    every = [(n, c, faults) for n in results for c, faults in results[n].items()]
    passed = sum(not f for _, _, f in every)
    took = time.time() - began
    print("%d of %d, in %.0f s, seed %d" % (passed, len(every), took, seed))
    if a.json:
        with open(a.json, "w") as f:
            json.dump({"session": a.session, "dir": directory, "before": old, "seed": seed, "seconds": round(took, 1), "doubted": doubted, "passed": passed, "total": len(every),
                       "checks": [{"stage": n, "name": c, "ok": not f, "seen": f[:20], "times": len(f)} for n, c, f in every]}, f, indent=1, ensure_ascii=False)
    if doubted:
        print("NOT TO BE TRUSTED: PostgreSQL had no connections left in %s. Run it again when others use it less." % ", ".join(doubted))
        sys.exit(3)
    sys.exit(0 if passed == len(every) else 1)


def show(name, checks, took):
    for check, faults in checks.items():
        if faults:
            print("FAIL %s: %s: %s%s" % (name, check, short(faults[0], 700).replace("\n", " | "), " (and %d more)" % (len(faults) - 1) if len(faults) > 1 else ""))
        else:
            print("ok   %s: %s" % (name, check))


def sweep():
    """Kills the programs, and drops the databases, of judges that are no more."""

    def gone(name):
        pid = name.split("_")[1]
        return pid.isdigit() and not os.path.exists("/proc/" + pid)

    kill_programs(gone)
    for name in psql("select datname from pg_database where datname like 'judge\\_%'").split():
        if gone(name):
            psql('drop database if exists "%s" with (force)' % name)


def room():
    """How many connections PostgreSQL has left."""
    return int(psql("select current_setting('max_connections')::int - count(*) from pg_stat_activity"))


def run_all(names, a, seed, directory, old, logs, results, doubted):
    fork = multiprocessing.get_context("fork")
    run = "judge_%d_%06x" % (os.getpid(), random.SystemRandom().randrange(16**6))
    waiting, running, times = list(names), {}, {}
    patience = time.time() + 180
    try:
        while waiting or running:
            for n in list(waiting):
                weight = STAGES[n][0]
                if not running or sum(STAGES[m][0] for m in running) + weight <= a.slots:
                    if room() < 150 and time.time() < patience:
                        break  # others have them
                    waiting.remove(n)
                    times[n] = times.get(n, 0) + 1
                    out = os.path.join(logs, n + ".json")
                    with contextlib.suppress(OSError):
                        os.remove(out)
                    p = fork.Process(target=play, args=(n, a.session, directory, seed, logs, run, old, out))
                    p.start()
                    running[n] = (p, out, time.time())
            for n, (p, out, since) in list(running.items()):
                late = time.time() - since > STAGE_MOST + 60
                if p.is_alive() and not late:
                    continue
                if late:
                    p.kill()
                p.join()
                del running[n]
                seen = {"checks": {}, "why": "the stage was broken", "took": time.time() - since}
                if os.path.exists(out):
                    with open(out) as f:
                        seen = json.load(f)
                clean(run, n)
                checks = {c: seen["checks"].get(c, ["it did not get there: %s" % (seen["why"] or "what comes before failed")]) for c in checks_of(n, a.session)}
                checks.update({c: f for c, f in seen["checks"].items() if c not in checks})
                if seen.get("full") and any(checks.values()):
                    print("     %s: PostgreSQL had no connections left, by the fault of whoever has them, and %d checks failed%s" % (n, sum(map(bool, checks.values())), "; it is played again" if times[n] < 3 else ""))
                    if times[n] < 3:
                        waiting.append(n)
                        patience = time.time() + 180
                        continue
                    doubted.append(n)
                if seen["why"] and all(not f for f in checks.values()):
                    checks["the stage"] = [seen["why"]]
                results[n] = checks
                show(n, checks, seen["took"])
                print("     %s took %.0f s%s" % (n, seen["took"], "; the machine is loaded: PostgreSQL took up to %.1f s to say hello" % seen["lag"] if seen.get("lag", 0) > 0.3 else ""))
            time.sleep(0.05 if running else 1)
    finally:
        for n, (p, _, _) in running.items():
            p.kill()
            p.join()
            clean(run, n)


if __name__ == "__main__":
    main()
