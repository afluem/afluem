-- name: ReleaseStaleInterface :exec
UPDATE mta_nodes SET network_interface_id = NULL
WHERE network_interface_id = sqlc.arg(network_interface_id)::text AND id <> sqlc.arg(id)::text
    AND seen_at <= now() - make_interval(secs => sqlc.arg(stale_seconds)::float8);

-- name: SeeMTANode :many
INSERT INTO mta_nodes AS n (id, instance, network_interface_id, started_at, seen_at, settings)
VALUES (sqlc.arg(id), sqlc.arg(instance), sqlc.narg(network_interface_id), now(), now(), sqlc.arg(settings))
ON CONFLICT (id) DO UPDATE SET
    instance = EXCLUDED.instance,
    network_interface_id = EXCLUDED.network_interface_id,
    settings = EXCLUDED.settings,
    started_at = CASE WHEN n.instance = EXCLUDED.instance THEN n.started_at ELSE now() END,
    seen_at = now()
WHERE n.instance = EXCLUDED.instance OR n.seen_at <= now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
RETURNING *;

-- name: LeaveMTANode :exec
UPDATE mta_nodes SET seen_at = least(seen_at, now() - make_interval(secs => sqlc.arg(stale_seconds)::float8))
WHERE id = sqlc.arg(id) AND instance = sqlc.arg(instance);

-- name: OwnInterfaceIPs :execrows
UPDATE ips SET node_id = sqlc.arg(node)::text
WHERE network_interface_id = sqlc.arg(network_interface_id)::text AND node_id IS DISTINCT FROM sqlc.arg(node)::text;

-- name: AdoptLocalIPs :execrows
UPDATE ips SET node_id = sqlc.arg(node)::text
WHERE private_address = ANY(sqlc.arg(addresses)::text[]) AND node_id IS DISTINCT FROM sqlc.arg(node)::text
    AND NOT EXISTS (
        SELECT 1 FROM mta_nodes o
        WHERE o.id = ips.node_id AND o.seen_at > now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
    );

-- name: ListLiveMTANodes :many
SELECT n.*, (SELECT count(*) FROM ips WHERE ips.node_id = n.id)::int AS addresses
FROM mta_nodes n
WHERE n.seen_at > now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
ORDER BY n.id;

-- name: ListMTANodeInterfaces :many
SELECT DISTINCT network_interface_id::text FROM mta_nodes
WHERE network_interface_id IS NOT NULL AND seen_at > now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
ORDER BY 1;

-- name: PoolHasLiveSender :one
SELECT EXISTS (
    SELECT 1 FROM ips
    JOIN mta_nodes n ON n.id = ips.node_id
    WHERE ips.pool_id = $1 AND ips.state IN ('warming', 'active') AND ips.reverse_dns_at IS NOT NULL
        AND ips.paused_at IS NULL AND ips.private_address IS NOT NULL
        AND n.seen_at > now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
);

-- name: PoolsWithoutSender :many
SELECT p.id, p.name, (SELECT max(n.seen_at) FROM ips i JOIN mta_nodes n ON n.id = i.node_id WHERE i.pool_id = p.id)::timestamptz AS last_seen
FROM ip_pools p
WHERE EXISTS (SELECT 1 FROM mta_queue q WHERE q.pool_id = p.id AND q.state = 'queued')
    AND NOT EXISTS (
        SELECT 1 FROM ips
        JOIN mta_nodes n ON n.id = ips.node_id
        WHERE ips.pool_id = p.id AND ips.state IN ('warming', 'active') AND ips.reverse_dns_at IS NOT NULL
            AND ips.paused_at IS NULL AND ips.private_address IS NOT NULL
            AND n.seen_at > now() - make_interval(secs => sqlc.arg(stale_seconds)::float8)
    )
ORDER BY p.name;

-- name: ListMTANodes :many
SELECT n.*, (n.seen_at > now() - make_interval(secs => sqlc.arg(stale_seconds)::float8))::boolean AS live,
    (SELECT count(*) FROM ips WHERE ips.node_id = n.id)::int AS addresses
FROM mta_nodes n
WHERE n.seen_at > now() - make_interval(secs => sqlc.arg(forget_seconds)::float8)
ORDER BY n.id;
