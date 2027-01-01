package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5"
)

// Source and ID are both necessary. The same node number can appear in two
// snapshots. Never infer the source from a URL, the latest import, or a name.
type legacyNodeRecord struct {
	Source     string      `json:"source"`
	Revision   int64       `json:"revision"`
	Node       FCBoardNode `json:"node"`
	Number     int64       `json:"number"`
	Access     []string    `json:"access"`
	Imported   bool        `json:"imported"`
	Meter      bool        `json:"meter"`
	Linked     bool        `json:"linked"`
	Runtime    bool        `json:"runtime"`
	Private    bool        `json:"private"`
	LastConfig int64       `json:"last_config"`
	LastUsers  int64       `json:"last_users"`
	LastPush   int64       `json:"last_push"`
	Online     int64       `json:"online"`
	Sampled    int64       `json:"sampled"`
}
type legacyNodeChange struct {
	Action       string          `json:"action"`
	Source       string          `json:"source"`
	Revision     int64           `json:"revision"`
	Node         FCBoardNode     `json:"node"`
	Number       int64           `json:"number"`
	Access       []string        `json:"access"`
	Token        string          `json:"token"`
	Private      json.RawMessage `json:"private"`
	ClearPrivate bool            `json:"clear_private"`
	Order        []struct {
		ID       int64 `json:"id"`
		Revision int64 `json:"revision"`
	} `json:"order"`
}

func (s *Server) nodeRuntime(source string, id int64) (FCBoardNodeLink, bool) {
	if s.FCBoard != nil {
		l, ok := s.FCBoard.NodeLinks[id]
		if ok && l.Source == source {
			return l, true
		}
	}
	return FCBoardNodeLink{}, false
}
func (s *Server) legacyCatalog(q *request) (any, error) {
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	rows, e := s.DB.Query(q, `SELECT n.source,n.revision,n.definition,n.legacy_id,
 ARRAY(SELECT group_id FROM fcboard_node_groups WHERE source=n.source AND legacy_id=n.legacy_id ORDER BY group_id),
 n.import_source IS NOT NULL,coalesce(b.cut<=extract(epoch FROM now()),false),n.token_hash<>'',false,n.sealed IS NOT NULL,
 coalesce(c.last_config,0),coalesce(c.last_users,0),coalesce(c.last_push,0),coalesce(c.online,0),coalesce(c.sampled,0)
 FROM fcboard_nodes n LEFT JOIN fcboard_barriers b USING(source,legacy_id)
 LEFT JOIN fcboard_node_contact c USING(source,legacy_id)
 WHERE n.retired_at=0 ORDER BY n.source,(n.definition->>'rank')::int,n.legacy_id`)
	if e != nil {
		return nil, e
	}
	list, e := pgx.CollectRows(rows, pgx.RowToStructByPos[legacyNodeRecord])
	if e != nil {
		return nil, e
	}
	for i := range list {
		r := &list[i]
		r.Number = r.Node.number()
		_, r.Runtime = s.nodeRuntime(r.Source, r.Node.ID)
		r.Linked = r.Linked || r.Runtime
	}
	rows, e = s.DB.Query(q, "SELECT source FROM fcboard_import ORDER BY source")
	if e != nil {
		return nil, e
	}
	sources, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return nil, e
	}
	rows, e = s.DB.Query(q, "SELECT id,name FROM access_groups ORDER BY name,id")
	if e != nil {
		return nil, e
	}
	groups, e := pgx.CollectRows(rows, pgx.RowToStructByPos[api.PlanName])
	if e != nil {
		return nil, e
	}
	c, e := s.readLegacy(q)
	if e != nil {
		return nil, e
	}
	return map[string]any{"nodes": list, "sources": sources, "groups": groups, "active": s.legacyActive(c), "bridge": s.FCBoard.enabled() && !s.MigrationOnly}, nil
}

func legacyAAD(source string, id int64) []byte {
	return []byte(fmt.Sprintf("%s/%d", source, id))
}
func (s *Server) legacySave(q *request) (any, error) {
	if !q.staff.HasRole("manager") {
		return nil, forbidden
	}
	var v legacyNodeChange
	if _, e := strictjson.Value(q.raw, 256<<10); e != nil || q.decode(&v) != nil || !fcName.MatchString(v.Source) || v.Revision < 0 {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, e := tx.Exec(q, "SELECT pg_advisory_xact_lock(62381109)"); e != nil {
			return e
		}
		if e := lockPlan(q, tx); e != nil {
			return e
		}
		if v.Action == "order" {
			return legacySort(q, tx, v)
		}
		return s.legacyWrite(q, tx, &v)
	})
	return map[string]any{"id": v.Node.ID, "source": v.Source}, e
}
func legacySort(ctx context.Context, tx pgx.Tx, v legacyNodeChange) error {
	var count int
	if e := tx.QueryRow(ctx, "SELECT count(*) FROM fcboard_nodes WHERE source=$1 AND retired_at=0", v.Source).Scan(&count); e != nil {
		return e
	}
	if count != len(v.Order) || count < 1 || count > 10000 {
		return conflict
	}
	ids := make([]int64, 0, count)
	revs := make([]int64, 0, count)
	for _, i := range v.Order {
		ids = append(ids, i.ID)
		revs = append(revs, i.Revision)
	}
	tag, e := tx.Exec(ctx, `UPDATE fcboard_nodes n SET definition=jsonb_set(definition,'{rank}',to_jsonb(o.pos)),revision=n.revision+1
 FROM unnest($2::bigint[],$3::bigint[]) WITH ORDINALITY o(id,rev,pos)
 WHERE n.source=$1 AND n.retired_at=0 AND n.legacy_id=o.id AND n.revision=o.rev`, v.Source, ids, revs)
	if e != nil {
		return e
	}
	if tag.RowsAffected() != int64(count) {
		return conflict
	}
	return nil
}

func (s *Server) legacyWrite(ctx context.Context, tx pgx.Tx, v *legacyNodeChange) error {
	src, n := v.Source, &v.Node
	now := time.Now().Unix()
	var old FCBoardNode
	var hash string
	var sealed []byte
	var meter, imported bool
	if v.Revision == 0 {
		if v.Action != "save" || n.ID != 0 || n.Enabled {
			return bad
		}
		low := fcNodeID(n.kind(), 1)
		if low == 0 {
			return bad
		}
		if v.Number == 0 {
			if e := tx.QueryRow(ctx, `SELECT coalesce(max(legacy_id),$2::bigint-1)+1 FROM fcboard_nodes WHERE source=$1 AND legacy_id BETWEEN $2 AND $3`, src, low, low+fcSpan-2).Scan(&n.ID); e != nil {
				return e
			}
			if n.ID >= low+fcSpan-1 {
				return conflict
			}
		} else {
			n.ID = fcNodeID(n.kind(), v.Number)
		}
		if n.ID == 0 {
			return bad
		}
		if n.Options != nil {
			n.Options.Created = now
		}
		if n.Rank == 0 {
			if e := tx.QueryRow(ctx, `SELECT least(2147483647,coalesce(max((definition->>'rank')::bigint),0)+1) FROM fcboard_nodes WHERE source=$1 AND retired_at=0`, src).Scan(&n.Rank); e != nil {
				return e
			}
		}
	} else {
		e := tx.QueryRow(ctx, `SELECT definition,token_hash,sealed,import_source IS NOT NULL,EXISTS(SELECT FROM fcboard_barriers b WHERE b.source=n.source AND b.legacy_id=n.legacy_id AND b.cut<=$4)
  FROM fcboard_nodes n WHERE source=$1 AND legacy_id=$2 AND revision=$3 AND retired_at=0 FOR UPDATE`, src, n.ID, v.Revision, now).Scan(&old, &hash, &sealed, &imported, &meter)
		if errors.Is(e, pgx.ErrNoRows) {
			return conflict
		}
		if e != nil {
			return e
		}
		if v.Action == "toggle" || v.Action == "remove" {
			*n = old
			n.Enabled = v.Action == "toggle" && !old.Enabled
			if e := tx.QueryRow(ctx, "SELECT ARRAY(SELECT group_id FROM fcboard_node_groups WHERE source=$1 AND legacy_id=$2)", src, n.ID).Scan(&v.Access); e != nil {
				return e
			}
			v.Token = ""
			v.Private = nil
			v.ClearPrivate = false
		} else if v.Action != "save" || old.kind() != n.kind() || n.Enabled != old.Enabled {
			return bad
		}
		if n.Options != nil {
			n.Options.Created = now
			if old.Options != nil && old.Options.Created != 0 {
				n.Options.Created = old.Options.Created
			}
		}
		if old.Parent != n.Parent || old.Protocol != n.Protocol {
			if old.Enabled {
				return api.Error{Code: "legacy_disable_first"}
			}
			if old.Protocol != n.Protocol {
				sealed = nil
			}
		}
	}
	var children, duplicate bool
	if e := tx.QueryRow(ctx, `SELECT
 EXISTS(SELECT FROM fcboard_nodes WHERE source=$1 AND retired_at=0 AND (definition->>'parent')::bigint=$2),
 EXISTS(SELECT FROM fcboard_nodes WHERE source=$1 AND retired_at=0 AND legacy_id<>$2 AND definition->>'name'=$3)`, src, n.ID, n.Name).Scan(&children, &duplicate); e != nil {
		return e
	}
	if children && (v.Action == "remove" || n.Parent != 0 || n.Protocol != old.Protocol) {
		return api.Error{Code: "legacy_has_children"}
	}
	if v.Action == "remove" {
		if _, e := tx.Exec(ctx, "DELETE FROM fcboard_node_groups WHERE source=$1 AND legacy_id=$2", src, n.ID); e != nil {
			return e
		}
		// Preserve the number and metering history. An authenticated retired server
		// receives an empty roster rather than continuing to cache its old users.
		_, e := tx.Exec(ctx, `UPDATE fcboard_nodes SET retired_at=$3,enabled=false,revision=revision+1,sealed=NULL,
   definition=jsonb_set(definition,'{enabled}','false') WHERE source=$1 AND legacy_id=$2`, src, n.ID, now)
		return e
	}
	if duplicate {
		return api.Error{Code: "legacy_duplicate_name"}
	}
	if n.Parent != 0 {
		var parent FCBoardNode
		e := tx.QueryRow(ctx, "SELECT definition FROM fcboard_nodes WHERE source=$1 AND legacy_id=$2 AND retired_at=0", src, n.Parent).Scan(&parent)
		if e != nil && !errors.Is(e, pgx.ErrNoRows) {
			return e
		}
		if e != nil || parent.Parent != 0 || parent.Protocol != n.Protocol || parent.kind() != n.kind() || parent.ID == n.ID {
			return api.Error{Code: "legacy_parent"}
		}
		if n.Enabled && !parent.Enabled {
			return api.Error{Code: "legacy_parent_disabled"}
		}
		if v.Action == "save" {
			n.Options = nil
			n.Rate = parent.Rate
			n.Pin = ""
			hash = ""
			sealed = nil
		}
	}
	if len(v.Access) > 2000 || n.Enabled && len(v.Access) == 0 && !n.Hidden {
		return api.Error{Code: "legacy_group"}
	}
	if v.Action == "save" {
		n.Groups = nil
	}
	// Keep the original listen port when the public entry changes later.
	if n.Options != nil && n.Options.ServerPort == 0 && n.Parent == 0 && v.Action == "save" {
		n.Options.ServerPort = n.primary().Port
	}
	if !n.valid() {
		return api.Error{Code: "legacy_invalid_node"}
	}
	if v.Action == "save" {
		// Even distinct node names can expand to the same YAML key.
		rows, e := tx.Query(ctx, `SELECT definition FROM fcboard_nodes WHERE source=$1 AND legacy_id<>$2 AND retired_at=0 AND
   (starts_with(definition->>'name',$3::text||'｜') OR starts_with($3,(definition->>'name')||'｜'))`, src, n.ID, n.Name)
		if e != nil {
			return e
		}
		defer rows.Close()
		seen := map[string]bool{}
		if !fcReserveNames(seen, *n) {
			return api.Error{Code: "legacy_duplicate_name"}
		}
		for rows.Next() {
			var other FCBoardNode
			if e = rows.Scan(&other); e != nil {
				return e
			}
			if !fcReserveNames(seen, other) {
				return api.Error{Code: "legacy_duplicate_name"}
			}
		}
		if rows.Err() != nil {
			return rows.Err()
		}
	}
	if v.Token != "" {
		if n.Parent != 0 || len(v.Token) < 16 || !validLegacyText(v.Token, 512) || strings.TrimSpace(v.Token) != v.Token {
			return api.Error{Code: "legacy_token"}
		}
		hash = api.Hash([]byte(v.Token))
	}
	if v.ClearPrivate {
		sealed = nil
	}
	if len(v.Private) > 0 {
		if n.Parent != 0 || v.ClearPrivate {
			return bad
		}
		if _, e := readPrivate(v.Private); e != nil {
			return api.Error{Code: "legacy_private"}
		}
		sealed = s.credentialCipher(fcCredentialLabel).Seal(nil, nil, v.Private, legacyAAD(src, n.ID))
	}
	runtime, linked := s.nodeRuntime(src, n.ID)
	if n.Parent == 0 && (v.Token != "" || n.Enabled) {
		effective := hash
		if effective == "" {
			effective = runtime.TokenHash
		}
		if effective != "" {
			var collision bool
			if e := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM fcboard_nodes WHERE source<>$1 AND legacy_id=$2 AND token_hash=$3 AND (definition->>'parent')::bigint=0)`, src, n.ID, effective).Scan(&collision); e != nil {
				return e
			}
			if s.FCBoard != nil {
				if other, ok := s.FCBoard.NodeLinks[n.ID]; ok && other.Source != src && other.TokenHash == effective {
					collision = true
				}
			}
			if collision {
				return api.Error{Code: "legacy_ambiguous_token"}
			}
		}
	}
	if n.Enabled && n.Parent == 0 {
		if imported && !meter {
			return api.Error{Code: "legacy_meter"}
		}
		if hash == "" && !linked {
			return api.Error{Code: "legacy_token"}
		}
		if !s.FCBoard.enabled() || s.MigrationOnly {
			return api.Error{Code: "legacy_inactive"}
		}
		var exists bool
		if e := tx.QueryRow(ctx, "SELECT EXISTS(SELECT FROM fcboard_import WHERE source=$1)", src).Scan(&exists); e != nil {
			return e
		}
		if !exists {
			return api.Error{Code: "legacy_source"}
		}
		if _, e := s.fcBuildConfig(src, *n, runtime.Config, sealed); e != nil {
			return api.Error{Code: "legacy_server_config"}
		}
	}
	if v.Revision == 0 {
		if _, e := tx.Exec(ctx, "INSERT INTO fcboard_nodes(source,legacy_id,definition,rate,enabled,token_hash,sealed) VALUES($1,$2,$3,$4,false,$5,$6)", src, n.ID, n, n.Rate, hash, sealed); e != nil {
			return e
		}
	} else {
		if _, e := tx.Exec(ctx, `UPDATE fcboard_nodes SET definition=$3,rate=$4,enabled=$5,token_hash=$6,sealed=$7,revision=revision+1
   WHERE source=$1 AND legacy_id=$2`, src, n.ID, n, n.Rate, n.Enabled, hash, sealed); e != nil {
			return e
		}
	}
	if !imported && !meter && n.Enabled {
		if _, e := tx.Exec(ctx, "INSERT INTO fcboard_barriers(source,legacy_id,cut) VALUES($1,$2,$3)", src, n.ID, now); e != nil {
			return e
		}
	}
	if _, e := tx.Exec(ctx, "DELETE FROM fcboard_node_groups WHERE source=$1 AND legacy_id=$2", src, n.ID); e != nil {
		return e
	}
	result, e := tx.Exec(ctx, `INSERT INTO fcboard_node_groups(source,legacy_id,group_id) SELECT $1,$2,id FROM access_groups WHERE id=ANY($3::text[])`, src, n.ID, v.Access)
	if e != nil {
		return e
	}
	if result.RowsAffected() != int64(len(v.Access)) {
		return api.Error{Code: "legacy_group"}
	}
	return nil
}
