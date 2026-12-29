run() {
  local label="$1" sql="$2"
  local t0=$(python3 -c 'import time;print(time.time())')
  local n=$(sqlite3 seed.db "$sql" | wc -l | tr -d ' ')
  local t1=$(python3 -c 'import time;print(time.time())')
  printf "%-34s hits=%-6s wall=%.0f ms\n" "$label" "$n" "$(python3 -c "print(($t1-$t0)*1000)")"
}
echo "== 22,064 messages · 单进程冷/热混合 =="
run "COUNT(*)  LIKE '%聚合根%'"        "SELECT COUNT(*) FROM messages WHERE LOWER(search_text) LIKE '%聚合根%';"
run "SELECT     LIKE '%聚合根%' limit30" "SELECT id FROM messages WHERE LOWER(search_text) LIKE '%聚合根%' ORDER BY created_at DESC LIMIT 30;"
run "COUNT(*)  LIKE multi-token AND"   "SELECT COUNT(*) FROM messages WHERE LOWER(search_text) LIKE '%alpha%' AND LOWER(search_text) LIKE '%omega%';"
run "FTS5 MATCH '聚合根'"              "SELECT message_id FROM messages_fts WHERE messages_fts MATCH '聚合根' LIMIT 30;"
run "FTS5 MATCH 'alpha AND omega'"     "SELECT message_id FROM messages_fts WHERE messages_fts MATCH 'alpha AND omega' LIMIT 30;"
