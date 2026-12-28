import http.client
import http.server
import json
import sqlite3
import os
import random
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.request

seed, secs = int(sys.argv[1]), float(sys.argv[2])
port = int(sys.argv[3]) if len(sys.argv) > 3 else 8300 + seed % 50 * 2
X = os.environ["TIDE_DIR"]
DB = os.environ.get("CHAOS_DATABASE_URL", "")
R = random.Random(seed)
S = tempfile.mkdtemp(prefix=f"tide-chaos-{seed}-")
D = f"{S}/p"
os.makedirs(D + "/stack/plans")
os.makedirs(S + "/home")
KEY = "local-admin-" + R.choice("abcdef") * 40
G = f"http://127.0.0.1:{port}"


def env(**k):
    e = {"PATH": os.environ["PATH"], "HOME": S + "/home", "TIDE_GATEWAY_ADMIN_KEY": KEY}
    e.update(k)
    return e


def api(m, u, body=None):
    r = urllib.request.Request(
        u,
        method=m,
        headers={"Authorization": "Bearer " + KEY, "content-type": "application/json"},
        data=None if body is None else json.dumps(body).encode(),
    )
    try:
        with urllib.request.urlopen(r, timeout=20) as x:
            c, b = x.status, x.read()
    except urllib.error.HTTPError as e:
        c, b = e.code, e.read()
    try:
        return c, json.loads(b)
    except Exception:
        return c, b.decode(errors="replace")


def start():
    e = env(
        TIDE_GATEWAY_MASTER_KEY="b" * 64,
        TIDE_GATEWAY_ADDR=f"127.0.0.1:{port}",
        TIDE_GATEWAY_DATABASE_URL=DB or f"sqlite:{S}/gateway.db",
        GOMAXPROCS="2",
    )
    p = subprocess.Popen([X + "/tide-gateway"], env=e, stdout=open(f"{S}/gateway.log", "a"), stderr=subprocess.STDOUT, cwd=S)
    for _ in range(100):
        try:
            urllib.request.urlopen(f"{G}/healthz", timeout=1)
            return p
        except Exception:
            time.sleep(0.3)
    raise SystemExit("the gateway did not start:\n" + open(f"{S}/gateway.log").read()[-2000:])


def w(p, s):
    os.makedirs(os.path.dirname(p), exist_ok=True)
    open(p, "w").write(s)


fault = {"at": -1, "mode": None, "n": 0}
lk = threading.Lock()


class H(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(s, *a):
        pass

    def do(s):
        n = int(s.headers.get("content-length") or 0)
        body = s.rfile.read(n) if n else None
        with lk:
            fault["n"] += 1
            hit = fault["n"] == fault["at"]
            md = fault["mode"]
            lag = fault.get("lag", 0)
        if lag and s.command != "GET":
            time.sleep(lag)
        if hit and md in ("502", "429"):
            s.send_response(int(md))
            s.send_header("retry-after", "0")
            s.send_header("content-length", "0")
            s.end_headers()
            return
        if hit and md == "cut":
            s.close_connection = True
            s.connection.close()
            return
        try:
            c = http.client.HTTPConnection("127.0.0.1", port, timeout=20)
            c.request(s.command, s.path, body, {k: v for k, v in s.headers.items() if k.lower() != "host"})
            r = c.getresponse()
            d = r.read()
        except OSError:
            s.close_connection = True
            s.connection.close()
            return
        if hit and md == "lost":
            s.close_connection = True
            s.connection.close()
            return
        s.send_response(r.status)
        s.send_header("content-type", "application/json")
        if r.getheader("stack-lock-checked") == "1":
            s.send_header("stack-lock-checked", "1")
        s.send_header("content-length", str(len(d)))
        s.end_headers()
        s.wfile.write(d)

    do_GET = do_POST = do_PUT = do_PATCH = do_DELETE = do


class Q(http.server.ThreadingHTTPServer):
    def handle_error(s, *a):
        pass


g = start()
w(D + "/tide.yaml", "format: 1\nproject: chaos\n")
px = Q(("127.0.0.1", port + 1), H)
threading.Thread(target=px.serve_forever, daemon=True).start()
U = f"http://127.0.0.1:{port + 1}"
git, hand, log, bad, stats = {}, {}, [], [], {}


def save():
    for n, l in git.items():
        w(f"{D}/stack/plans/{n}.yaml", f"id: {n}\nname: {n}\nquota_def:\n  requests:\n    per_day:\n      limit: {l}\n      reset: fixed_daily\n")


def live():
    c, d = api("GET", G + "/admin/quota/plans")
    rows = d if isinstance(d, list) else (d.get("rows") or next((v for v in d.values() if isinstance(v, list)), [])) if isinstance(d, dict) else []
    return {p["id"]: p["quota_def"]["requests"]["per_day"]["limit"] for p in rows}


def run(*a, url=G):
    p = subprocess.run([X + "/tide", "apply", D, "--gateway", url, "--yes", *a], capture_output=True, text=True, env=env(), timeout=300, stdin=subprocess.DEVNULL)
    return p.returncode, p.stdout + p.stderr


def background(url=G):
    return subprocess.Popen([X + "/tide", "apply", D, "--gateway", url, "--yes"], env=env(), stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, stdin=subprocess.DEVNULL)


def expire():
    if DB.startswith("postgres"):
        subprocess.run(["psql", DB, "-qc", "UPDATE gateway_stack_lock SET expires_at_ns = 1"], check=False, capture_output=True)
        return
    try:
        c = sqlite3.connect(f"{S}/gateway.db", timeout=10)
        c.execute("UPDATE gateway_stack_lock SET expires_at_ns = 1")
        c.commit()
        c.close()
    except sqlite3.Error as e:
        log.append(f"expire {e}")


def killed_midway():
    fault["lag"] = 0.03
    p = background(U)
    time.sleep(R.random() * 0.6)
    p.kill()
    p.wait()
    fault["lag"] = 0
    time.sleep(0.05)
    expire()
    return p.returncode


def note(x):
    log.append(x)
    stats[x.split(" ")[0]] = stats.get(x.split(" ")[0], 0) + 1


def broken(why, o=""):
    bad.append(why)
    print(f"BROKEN seed={seed} step={len(log)}: {why}\n   last: {log[-6:]}\n   {o.strip()[-600:]}", flush=True)


def bump(k):
    for n in R.sample(sorted(git), min(k, len(git))):
        git[n] = R.randint(1, 10**6)
    save()


try:
    for i in range(12):
        git[f"p{i}"] = i + 1
    save()
    rc, o = run()
    if rc:
        broken("first apply", o)
    bump(len(git))
    fault["lag"] = 1.5
    started = time.time()
    rc, o = run(url=U)
    fault["lag"] = 0
    if rc or time.time() - started < 16:
        broken(f"an apply that outlives one renewal of its hold (rc={rc}, {time.time() - started:.0f} s)", o)
    end = time.time() + secs
    while time.time() < end and len(bad) < 3:
        x = R.choices(["git", "new", "hand", "kill", "net", "reboot", "two", "force", "killhand", "race"], [4, 1, 3, 4, 4, 1, 2, 1, 3, 2])[0]
        if x == "git":
            bump(R.randint(1, 6))
            note("git")
        elif x == "new" and len(git) < 60:
            git[f"p{len(git)}"] = R.randint(1, 99)
            save()
            note("new")
        elif x == "hand":
            n = R.choice(sorted(git))
            if n in live():
                v = R.randint(10**7, 10**8)
                api("PUT", f"{G}/admin/quota/plans/{n}", {"quota_def": {"requests": {"per_day": {"limit": v, "reset": "fixed_daily"}}}})
                hand[n] = v
                note(f"hand {n}")
        elif x == "kill":
            bump(R.randint(3, 12))
            note(f"kill rc={killed_midway()}")
            if R.random() < 0.5:
                bump(R.randint(1, 5))
                note("git")
        elif x == "net":
            bump(R.randint(1, 8))
            fault.update(n=0, at=R.randint(1, 40), mode=R.choice(["502", "429", "cut", "lost"]))
            rc, o = run(url=U)
            note(f"net {fault['mode']}@{fault['at']} rc={rc}")
            fault["at"] = -1
            if rc and not hand:
                broken(f"one network failure ({fault['mode']}) stopped the deploy", o)
        elif x == "reboot":
            p = background()
            time.sleep(R.random() * 0.04)
            g.kill()
            g.wait()
            g = start()
            p.wait(300)
            expire()
            note("reboot")
        elif x == "two":
            bump(R.randint(1, 8))
            ps = [background() for _ in (1, 2)]
            [p.wait(300) for p in ps]
            note("two")
        elif x == "killhand":
            bump(R.randint(3, 12))
            killed_midway()
            n = R.choice(sorted(git))
            if n in live():
                v = R.randint(10**7, 10**8)
                api("PUT", f"{G}/admin/quota/plans/{n}", {"quota_def": {"requests": {"per_day": {"limit": v, "reset": "fixed_daily"}}}})
                hand[n] = v
            note(f"killhand {n}")
        elif x == "race" and not hand:
            other = {n: (git[n] if i % 2 else R.randint(1, 10**6)) for i, n in enumerate(sorted(git))}
            D2 = f"{S}/q"
            shutil.rmtree(D2, ignore_errors=True)
            shutil.copytree(D, D2)
            for n, l in other.items():
                w(f"{D2}/stack/plans/{n}.yaml", f"id: {n}\nname: {n}\nquota_def:\n  requests:\n    per_day:\n      limit: {l}\n      reset: fixed_daily\n")
            bump(len(git))
            fault["lag"] = 0.05
            first = background(U)
            time.sleep(0.25 + R.random() * 0.2)
            second = subprocess.Popen([X + "/tide", "apply", D2, "--gateway", G, "--yes"], env=env(), stdout=subprocess.PIPE, stderr=subprocess.STDOUT, stdin=subprocess.DEVNULL, text=True)
            first.wait(300)
            fault["lag"] = 0
            o, _ = second.communicate(timeout=300)
            L = live()
            mine = all(L.get(n) == git[n] for n in git)
            theirs = all(L.get(n) == other[n] for n in other)
            if not (mine or theirs):
                broken("two applies of different files left a mix of both", o)
            elif theirs and not mine:
                git.update(other)
                save()
            note("race")
            if not (mine or theirs):
                run("--force")
                continue
        elif x == "force":
            run("--force")
            note("force")
            hand.clear()
        L = live()
        lost = [n for n, v in hand.items() if L.get(n) != v]
        if lost:
            broken(f"a change by hand was lost: {lost}")
            hand.clear()
            run("--force")
            continue
        rc, o = run()
        L = live()
        note(f"apply rc={rc}")
        if rc and not hand:
            broken("nobody touched the gateway, yet apply refuses", o)
            run("--force")
            continue
        lost = [n for n, v in hand.items() if L.get(n) != v]
        if lost:
            broken(f"a change by hand was overwritten without --force: {lost}", o)
        if rc == 0:
            off = [n for n in git if L.get(n) != git[n] and n not in hand]
            if off:
                broken(f"says applied, but the gateway differs: {off[:5]}", o)
            quiet = [n for n in hand if L.get(n) != git[n] and n not in o]
            if quiet:
                broken(f"a change by hand is kept without a word: {quiet}", o)
        if hand and R.random() < 0.4:
            run("--force")
            hand.clear()
            note("settle")
            L = live()
            off = [n for n in git if L.get(n) != git[n]]
            if off:
                broken(f"--force left {off[:4]}")
    run("--force")
    off = [n for n in git if live().get(n) != git[n]]
    if off:
        broken(f"the end is not clean: {off}")
    t = open(f"{S}/gateway.log").read()
    if "panic" in t:
        broken("the gateway crashed")
    e = [l for l in t.splitlines() if '"status":500' in l]
    if e:
        broken(f"{len(e)} answers 500: {e[0][:200]}")
finally:
    g.terminate()
    px.shutdown()
    if not bad:
        shutil.rmtree(S, ignore_errors=True)
print(f"seed {seed}: {len(log)} actions {stats} -> {'BROKEN ' + str(len(bad)) if bad else 'holds'}")
sys.exit(bool(bad))
