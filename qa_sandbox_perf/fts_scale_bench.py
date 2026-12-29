#!/usr/bin/env python3
"""FTS5 write-amplification + search-path benchmark on the CURRENT HEAD schema.

Replicates backend/internal/repository/sqlite.go:237 exactly:
  CREATE VIRTUAL TABLE messages_fts USING fts5(
      message_id UNINDEXED, conversation_id UNINDEXED, content,
      content='messages', content_rowid='rowid', tokenize='trigram')
and backend/internal/repository/repos.go UpdateStatus/Delete hot paths:
  DELETE FROM messages_fts WHERE message_id = ?        <- UNINDEXED column predicate
  DELETE FROM messages_fts WHERE conversation_id = ?   <- UNINDEXED column predicate
  INSERT INTO messages_fts(rowid,...) VALUES(?,?,?,?)
Scales the corpus to expose O(n) behaviour hidden at small row counts.
"""
import os, sqlite3, time, statistics, sys

DDL_MSG = """CREATE TABLE messages (
    id TEXT PRIMARY KEY,
    conversation_id TEXT,
    parts_json TEXT,
    search_text TEXT,
    search_index_version INTEGER,
    status TEXT,
    error_message TEXT,
    created_at TEXT
);"""
DDL_CONV = """CREATE TABLE conversations (
    id TEXT PRIMARY KEY, title TEXT, type TEXT, deleted_at TEXT
);"""
DDL_FTS = """CREATE VIRTUAL TABLE messages_fts USING fts5(
    message_id UNINDEXED,
    conversation_id UNINDEXED,
    content,
    content='messages',
    content_rowid='rowid',
    tokenize='trigram'
);"""

WORDS = ("alpha beta gamma delta epsilon zeta eta theta iota kappa lambda mu "
         "nu xi omicron pi rho sigma tau upsilon phi chi psi omega 数据 检索 性能 索引").split()


def corpus(n, width=90):
    for i in range(n):
        mid = f"m-{i:09d}"
        cid = f"c-{i % 50:04d}"
        text = " ".join(WORDS[(i * 7 + j) % len(WORDS)] for j in range(width))
        yield mid, cid, text


def build(path, n):
    if os.path.exists(path):
        os.remove(path)
    c = sqlite3.connect(path)
    c.execute("PRAGMA journal_mode=WAL")
    c.execute("PRAGMA synchronous=NORMAL")
    c.executescript(DDL_CONV + DDL_MSG + DDL_FTS)
    t0 = time.perf_counter()
    rows = list(corpus(n))
    c.executemany("INSERT INTO messages (id,conversation_id,search_text,search_index_version,status,created_at)"
                  " VALUES (?,?,?,?,?,?)",
                  [(m, cid, txt, 1, 'completed', f"2026-01-01T00:00:{i%60:02d}Z") for i, (m, cid, txt) in enumerate(rows)])
    t_msg = time.perf_counter() - t0
    t0 = time.perf_counter()
    c.execute("INSERT INTO messages_fts(rowid, message_id, conversation_id, content) "
              "SELECT rowid, id, conversation_id, search_text FROM messages")
    t_fts = time.perf_counter() - t0
    c.commit()
    return c, t_msg, t_fts


def timed(c, sql, param, repeat=5):
    xs = []
    for _ in range(repeat):
        t0 = time.perf_counter()
        c.execute(sql, param).fetchall()
        xs.append((time.perf_counter() - t0) * 1000)
    return min(xs), statistics.median(xs)


def main():
    scales = [int(x) for x in (sys.argv[1:] or [20000, 50000, 100000, 200000])]
    print(f"{'rows':>8} | {'plan(DELETE by message_id)':<44} | {'del_msg_id ms':>13} | {'del_rowid ms':>12} | "
          f"{'del_conv ms':>11} | {'MATCH>=3ch ms':>13} | {'LIKE 2ch ms':>11} | {'FTS size KB':>11}")
    print("-" * 168)
    out = []
    for n in scales:
        p = f"/tmp/ftsbench_{n}.db"
        c, t_msg, t_fts = build(p, n)
        plan = c.execute("EXPLAIN QUERY PLAN DELETE FROM messages_fts WHERE message_id = ?",
                         ("m-000000001",)).fetchall()
        plan_s = "; ".join(r[3] for r in plan)[:44]
        # --- write hot path: the exact statement UpdateStatus runs per streamed message
        c2 = sqlite3.connect(p)
        t0 = time.perf_counter()
        c2.execute("DELETE FROM messages_fts WHERE message_id = ?", ("m-000000500",))
        c2.commit()
        d_mid = (time.perf_counter() - t0) * 1000
        t0 = time.perf_counter()
        c2.execute("DELETE FROM messages_fts WHERE message_id = ?", ("m-000000501",))
        c2.commit()
        d_mid2 = (time.perf_counter() - t0) * 1000
        # control: delete by rowid (what a proper index would make this)
        rid = c2.execute("SELECT rowid FROM messages WHERE id='m-000000502'").fetchone()[0]
        t0 = time.perf_counter()
        c2.execute("DELETE FROM messages_fts WHERE rowid = ?", (rid,))
        c2.commit()
        d_rid = (time.perf_counter() - t0) * 1000
        # conversation-scoped purge (DeleteConversation path)
        t0 = time.perf_counter()
        c2.execute("DELETE FROM messages_fts WHERE conversation_id = ?", ("c-0007",))
        c2.rollback()
        d_conv = (time.perf_counter() - t0) * 1000
        # read paths: FTS MATCH (>=3 rune token) vs LIKE fallback (2-rune CJK token)
        m1 = c.execute("SELECT count(*) FROM messages_fts WHERE messages_fts MATCH ?", ('"alpha"',)).fetchone()[0]
        _, mmatch = timed(c, "SELECT rowid FROM messages_fts WHERE messages_fts MATCH ? LIMIT 30", ('"alpha"',))
        _, mlike = timed(c, "SELECT rowid FROM messages WHERE LOWER(search_text) LIKE ? LIMIT 30", ('%数据%',))
        size = os.path.getsize(p) // 1024
        print(f"{n:>8} | {plan_s:<44} | {max(d_mid,d_mid2):>13.2f} | {d_rid:>12.2f} | {d_conv:>11.2f} | "
              f"{mmatch:>13.2f} | {mlike:>11.2f} | {size:>11}")
        out.append((n, d_mid, d_rid, mmatch, mlike))
        c.close(); c2.close()
        for f in (p, p + "-wal", p + "-shm"):
            try: os.remove(f)
            except OSError: pass
    print("\nNOTE: MATCH returns rows=%s at smallest scale; LIKE column is the 2-rune CJK fallback path" % m1)


if __name__ == "__main__":
    main()
