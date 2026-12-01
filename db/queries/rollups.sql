-- name: AddRollup :exec
INSERT INTO delivery_rollups AS r (bucket, mailbox, sending_domain, sent, delivered, deferred, returned, complained, returned_recipient, returned_policy, returned_expired, suppressions_added, lat_0, lat_1, lat_2, lat_3, lat_4, lat_5, lat_6, lat_7, lat_8, lat_9, lat_10, lat_11)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22, $23, $24)
ON CONFLICT (bucket, mailbox, sending_domain) DO UPDATE SET
    sent = r.sent + EXCLUDED.sent,
    delivered = r.delivered + EXCLUDED.delivered,
    deferred = r.deferred + EXCLUDED.deferred,
    returned = r.returned + EXCLUDED.returned,
    complained = r.complained + EXCLUDED.complained,
    returned_recipient = r.returned_recipient + EXCLUDED.returned_recipient,
    returned_policy = r.returned_policy + EXCLUDED.returned_policy,
    returned_expired = r.returned_expired + EXCLUDED.returned_expired,
    suppressions_added = r.suppressions_added + EXCLUDED.suppressions_added,
    lat_0 = r.lat_0 + EXCLUDED.lat_0,
    lat_1 = r.lat_1 + EXCLUDED.lat_1,
    lat_2 = r.lat_2 + EXCLUDED.lat_2,
    lat_3 = r.lat_3 + EXCLUDED.lat_3,
    lat_4 = r.lat_4 + EXCLUDED.lat_4,
    lat_5 = r.lat_5 + EXCLUDED.lat_5,
    lat_6 = r.lat_6 + EXCLUDED.lat_6,
    lat_7 = r.lat_7 + EXCLUDED.lat_7,
    lat_8 = r.lat_8 + EXCLUDED.lat_8,
    lat_9 = r.lat_9 + EXCLUDED.lat_9,
    lat_10 = r.lat_10 + EXCLUDED.lat_10,
    lat_11 = r.lat_11 + EXCLUDED.lat_11;

-- name: ListRollups :many
SELECT * FROM delivery_rollups
WHERE bucket >= sqlc.arg(range_from)::timestamptz AND bucket < sqlc.arg(range_to)::timestamptz
ORDER BY bucket, mailbox, sending_domain;
