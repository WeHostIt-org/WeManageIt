-- $1 seconds (int) = 60
SELECT pid,
       usename AS "user",
       datname AS database,
       state,
       date_trunc('second', now() - coalesce(query_start, xact_start)) AS running,
       wait_event_type || ': ' || wait_event AS waits_for,
       pg_blocking_pids(pid) AS blocked_by,
       left(query, 300) AS query
FROM pg_stat_activity
WHERE pid <> pg_backend_pid()
  AND state <> 'idle'
  AND now() - coalesce(query_start, xact_start) > make_interval(secs => $1::int)
ORDER BY coalesce(query_start, xact_start)
