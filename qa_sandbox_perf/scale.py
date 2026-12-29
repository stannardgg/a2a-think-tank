import sqlite3,time
db=sqlite3.connect('seed.db')
c=db.cursor()
def q(sql,p=()):
    t=time.perf_counter(); c.execute(sql,p); r=c.fetchall(); return (time.perf_counter()-t)*1000, len(r)
print("rows   | LIKE_count+select(应用路径) | FTS MATCH(已建未用) | 倍数")
for target in (22064,44128,88256,176512):
    cur=c.execute("SELECT COUNT(*) FROM messages").fetchone()[0]
    while cur<target:
        c.execute("INSERT INTO messages (id,conversation_id,sender_type,parts_json,status,created_at,search_text) SELECT lower(hex(randomblob(16)))||'g',conversation_id,sender_type,'{}','completed',created_at,search_text FROM messages")
        db.commit(); cur=c.execute("SELECT COUNT(*) FROM messages").fetchone()[0]
    c.execute("DELETE FROM messages_fts"); c.execute("INSERT INTO messages_fts(message_id,conversation_id,content) SELECT id,conversation_id,search_text FROM messages"); db.commit()
    like=q("SELECT COUNT(*) FROM messages WHERE LOWER(search_text) LIKE '%聚合根%'")[0]+q("SELECT id FROM messages WHERE LOWER(search_text) LIKE '%聚合根%' ORDER BY created_at DESC LIMIT 30")[0]
    fts=q("SELECT message_id FROM messages_fts WHERE messages_fts MATCH 'alpha AND omega' LIMIT 30")[0]
    print(f"{cur:>6} | {like:>26.1f} ms | {fts:>18.1f} ms | {like/fts:>5.1f}x")
# 写放大：一次消息落库 = 1 INSERT + 1 DELETE + 1 INSERT(fts)，且池=1 全串行
t=time.perf_counter()
for i in range(300):
    mid=f'bench{i}'
    c.execute("INSERT INTO messages (id,conversation_id,sender_type,parts_json,status,created_at,search_text) VALUES (?,(SELECT id FROM conversations LIMIT 1),'user','{}','completed',datetime('now'),'性能韧性 bench 语料 alpha')",(mid,))
    c.execute("DELETE FROM messages_fts WHERE message_id=?",(mid,))
    c.execute("INSERT INTO messages_fts(message_id,conversation_id,content) VALUES (?,(SELECT id FROM conversations LIMIT 1),'性能韧性 bench 语料 alpha')",(mid,))
db.commit(); per=(time.perf_counter()-t)*1000/300
print(f"\n写路径(含 FTS 双写) 单条均摊: {per:.2f} ms  ->  MaxOpenConns(1) 下理论写上限 ≈ {1000/per:.0f} msg/s")
