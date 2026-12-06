package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/afluem/afluem/internal/requestlog"
	"github.com/afluem/afluem/internal/store"
)

// requestLogCountCap is the most requests a list counts.
const requestLogCountCap = 10_000

const msgRequestLogCursor = "cursor is not a next_cursor of this list"

// requestLogCursor encodes the last row of a page: its time and id.
func requestLogCursor(at time.Time, id string) *string {
	c := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(at.UnixMicro(), 10) + "." + id))
	return &c
}

func parseRequestLogCursor(cursor *string) (pgtype.Timestamptz, string, error) {
	if cursor == nil || *cursor == "" {
		return pgtype.Timestamptz{}, "", nil
	}
	b, err := base64.RawURLEncoding.DecodeString(*cursor)
	if err != nil {
		return pgtype.Timestamptz{}, "", badRequest(msgRequestLogCursor)
	}
	stamp, id, ok := strings.Cut(string(b), ".")
	micros, err := strconv.ParseInt(stamp, 10, 64)
	if !ok || err != nil || id == "" {
		return pgtype.Timestamptz{}, "", badRequest(msgRequestLogCursor)
	}
	return ts(time.UnixMicro(micros)), id, nil
}

// ListRequestLogs answers the requests of the window or range that match
// the search and the filters, newest first.
func (s Server) ListRequestLogs(ctx context.Context, req ListRequestLogsRequestObject) (ListRequestLogsResponseObject, error) {
	p := req.Params
	if err := checkLimit(p.Limit); err != nil {
		return nil, err
	}
	if err := checkEnums(p.Source, "source must be any of api_key, console, mcp, smtp"); err != nil {
		return nil, err
	}
	if err := checkEnums(p.Status, "status must be any of 2xx, 4xx, 5xx"); err != nil {
		return nil, err
	}
	if err := check(p.Q == nil || len(*p.Q) <= 200, "q must be at most 200 characters"); err != nil {
		return nil, err
	}
	if err := checkEnum(p.Window, "window must be 1h, 24h or 7d"); err != nil {
		return nil, err
	}
	if err := checkRange(p.Window, p.Start, p.End); err != nil {
		return nil, err
	}
	afterAt, afterID, err := parseRequestLogCursor(p.Cursor)
	if err != nil {
		return nil, err
	}
	limit := 25
	if p.Limit != nil {
		limit = *p.Limit
	}
	_, from, to := bounds(p.Window, p.Start, p.End, time.Now())
	sources := []string{}
	if p.Source != nil {
		for _, v := range *p.Source {
			sources = append(sources, string(v))
		}
	}
	classes := []int32{}
	if p.Status != nil {
		for _, v := range *p.Status {
			classes = append(classes, int32(v[0]-'0'))
		}
	}
	words := []string{}
	if p.Q != nil {
		words = strings.Fields(strings.ToLower(*p.Q))
	}
	actor := ""
	if p.Actor != nil {
		actor = *p.Actor
	}
	q := store.New(s.pool)
	n, err := q.CountRequestLogs(ctx, store.CountRequestLogsParams{
		RangeFrom: ts(from), RangeTo: ts(to), Sources: sources, Classes: classes, Actor: actor, Words: words, RowLimit: requestLogCountCap + 1,
	})
	if err != nil {
		return nil, err
	}
	rows, err := q.ListRequestLogs(ctx, store.ListRequestLogsParams{
		RangeFrom: ts(from), RangeTo: ts(to), Sources: sources, Classes: classes, Actor: actor, Words: words,
		AfterAt: afterAt, AfterID: afterID, RowLimit: int32(limit + 1),
	})
	if err != nil {
		return nil, err
	}
	out := ListRequestLogs200JSONResponse{Data: []RequestLog{}, Total: int(min(n, requestLogCountCap)), TotalCapped: n > requestLogCountCap}
	for i, r := range rows {
		if i == limit {
			last := rows[limit-1]
			out.HasMore, out.NextCursor = true, requestLogCursor(last.At.Time, last.ID)
			break
		}
		out.Data = append(out.Data, requestLogOf(store.RequestLog{
			ID: r.ID, At: r.At, Source: r.Source, Method: r.Method, Path: r.Path, Operation: r.Operation, Status: r.Status,
			DurationMs: r.DurationMs, ActorType: r.ActorType, ActorID: r.ActorID, ActorName: r.ActorName, OnBehalfOf: r.OnBehalfOf,
			Ip: r.Ip, UserAgent: r.UserAgent, MessageIds: r.MessageIds,
		}))
	}
	return out, nil
}

func requestLogOf(r store.RequestLog) RequestLog {
	out := RequestLog{
		Id: r.ID, At: r.At.Time.UTC(), Source: RequestLogSource(r.Source), Method: r.Method, Path: r.Path,
		Operation: optional(r.Operation), Status: int(r.Status), DurationMs: int(r.DurationMs),
		Ip: optional(r.Ip), UserAgent: optional(r.UserAgent),
	}
	if r.ActorType != "" {
		out.Actor = &RequestLogActor{Type: RequestLogActorType(r.ActorType), Id: r.ActorID, Name: r.ActorName}
		if r.OnBehalfOf != "" {
			out.Actor.OnBehalfOf = new(openapi_types.Email(r.OnBehalfOf))
		}
		out.Actor.GrantId = optional(r.GrantID)
	}
	if len(r.MessageIds) > 0 {
		out.MessageIds = &r.MessageIds
	}
	return out
}

func requestLogBody(headers []byte, body *string, cut bool) RequestLogBody {
	out := RequestLogBody{Headers: map[string]string{}, Body: body, BodyTruncated: cut}
	_ = json.Unmarshal(headers, &out.Headers)
	return out
}

// GetRequestLog answers one request with its headers and bodies.
func (s Server) GetRequestLog(ctx context.Context, req GetRequestLogRequestObject) (GetRequestLogResponseObject, error) {
	notFound := problem{http.StatusNotFound, "no request " + req.Id + " in the log"}
	at, ok := requestlog.AtOf(req.Id)
	if !ok {
		return nil, notFound
	}
	r, err := store.New(s.pool).GetRequestLog(ctx, store.GetRequestLogParams{At: ts(at), ID: req.Id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound
	}
	if err != nil {
		return nil, err
	}
	row := requestLogOf(r)
	return GetRequestLog200JSONResponse{
		Id: row.Id, At: row.At, Source: row.Source, Method: row.Method, Path: row.Path, Operation: row.Operation,
		Status: row.Status, DurationMs: row.DurationMs, Actor: row.Actor, Ip: row.Ip, UserAgent: row.UserAgent,
		MessageIds: row.MessageIds, Query: optional(r.Query),
		Request:  requestLogBody(r.RequestHeaders, r.RequestBody, r.RequestTruncated),
		Response: requestLogBody(r.ResponseHeaders, r.ResponseBody, r.ResponseTruncated),
	}, nil
}
