package control

import (
	"context"
	"encoding/json"
	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/supportai"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (s *Server) aiKnowledge(q *request) (any, error) {
	manager := q.staff.HasRole("manager")
	data := map[string]json.RawMessage{}
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		cols, e := projection(q, tx, aiCollectionsSQL+" WHERE c.enabled OR $1 ORDER BY c.name", manager)
		if e != nil {
			return e
		}
		docs, e := projection(q, tx, `SELECT d.id,d.revision,d.collection,d.name,CASE WHEN $1 THEN d.source ELSE '' END AS source,
  d.enabled,d.updated,CASE WHEN $1 THEN d.imported ELSE 0 END AS imported,
 (SELECT count(*) FROM support_ai_chunks k WHERE k.document=d.id) AS chunks,
 (SELECT count(v.document) FROM support_ai_chunks k `+aiVectorJoin+` WHERE k.document=d.id AND d.enabled) AS indexed
  FROM support_ai_docs d JOIN support_ai_collections c ON c.id=d.collection WHERE $1 OR d.enabled AND c.enabled ORDER BY d.updated DESC,d.id`, manager)
		data["collections"] = cols
		data["documents"] = docs
		return e
	})
	return data, err
}
func (s *Server) aiReadDocument(q *request) (any, error) {
	var d api.KnowledgeDocument
	err := s.DB.QueryRow(q, `SELECT d.id,d.revision,d.collection,d.name,d.body,CASE WHEN $2 THEN d.source ELSE '' END,d.enabled,d.updated,
 (SELECT count(*) FROM support_ai_chunks k WHERE k.document=d.id) FROM support_ai_docs d JOIN support_ai_collections c ON c.id=d.collection
 WHERE d.id=$1 AND ($2 OR d.enabled AND c.enabled)`, q.r.PathValue("id"), q.staff.HasRole("manager")).Scan(&d.ID, &d.Revision, &d.Collection, &d.Name, &d.Body, &d.Source, &d.Enabled, &d.Updated, &d.Chunks)
	return d, err
}

func (s *Server) aiCollection(q *request) (any, error) {
	var c api.KnowledgeCollection
	if q.decode(&c) != nil {
		return nil, bad
	}
	c.Name = strings.TrimSpace(c.Name)
	if !aiText(c.Name, 1, 100) || !aiText(c.Description, 0, 500) {
		return nil, bad
	}
	if c.Mode == "" {
		c.Mode = "bm25"
	}
	if c.Mode == "bm25" {
		c.Embedding = ""
	} else if (c.Mode != "semantic" && c.Mode != "hybrid") || !shortName.MatchString(c.Embedding) {
		return nil, bad
	}
	return s.aiChange(q, "collection", c.AIRecord, func(tx pgx.Tx, key string) error {
		if c.Embedding != "" {
			var ok bool
			if e := tx.QueryRow(q, `SELECT EXISTS(SELECT 1 FROM support_ai_models m JOIN support_ai_providers p ON p.id=m.provider WHERE m.id=$1 AND m.kind='embedding' AND m.enabled AND p.enabled)`, c.Embedding).Scan(&ok); e != nil {
				return e
			}
			if !ok {
				return aiDisabled
			}
		}
		if _, e := tx.Exec(q, `DELETE FROM support_ai_vectors v USING support_ai_docs d WHERE d.collection=$1 AND v.document=d.id AND v.model<>$2`, key, c.Embedding); e != nil {
			return e
		}
		_, err := tx.Exec(q, `INSERT INTO support_ai_collections(id,name,description,enabled,mode,embedding,auto_reply) VALUES($1,$2,$3,$4,$5,nullif($6,''),$7)
   ON CONFLICT(id) DO UPDATE SET name=$2,description=$3,enabled=$4,mode=$5,embedding=excluded.embedding,auto_reply=$7,revision=support_ai_collections.revision+1`, key, c.Name, c.Description, c.Enabled, c.Mode, c.Embedding, c.AutoReply)
		return err
	})
}

func saveKnowledge(q *request, tx pgx.Tx, key string, d api.KnowledgeDocument, imported bool) error {
	d.Name = strings.TrimSpace(d.Name)
	d.Body = strings.TrimSpace(strings.ReplaceAll(d.Body, "\r\n", "\n"))
	if !shortName.MatchString(d.Collection) || !aiText(d.Name, 1, 200) || !aiText(d.Body, 1, 200000) || !aiText(d.Source, 0, 2048) {
		return bad
	}
	_, e := tx.Exec(q, `INSERT INTO support_ai_docs(id,collection,name,body,source,enabled,updated,imported) VALUES($1,$2,$3,$4,$5,$6,$7,CASE WHEN $8 THEN $7::bigint ELSE 0 END)
  ON CONFLICT(id) DO UPDATE SET collection=$2,name=$3,body=$4,source=$5,enabled=$6,updated=$7,revision=support_ai_docs.revision+1,imported=CASE WHEN $8 THEN $7::bigint ELSE support_ai_docs.imported END`, key, d.Collection, d.Name, d.Body, d.Source, d.Enabled, time.Now().Unix(), imported)
	if e != nil {
		return e
	}
	if _, e = tx.Exec(q, "DELETE FROM support_ai_chunks WHERE document=$1", key); e != nil {
		return e
	}
	_, e = tx.Exec(q, `INSERT INTO support_ai_chunks(document,part,body) SELECT $1,ord,t FROM unnest($2::text[]) WITH ORDINALITY AS chunk(t,ord)`, key, supportai.Chunks(d.Body))
	return e
}

func (s *Server) aiDocument(q *request) (any, error) {
	var d struct {
		api.KnowledgeDocument
		Imported bool `json:"imported,omitempty"`
	}
	if q.decode(&d) != nil {
		return nil, bad
	}
	return s.aiChange(q, "document", d.AIRecord, func(tx pgx.Tx, key string) error { return saveKnowledge(q, tx, key, d.KnowledgeDocument, d.Imported) })
}
func (s *Server) aiImport(q *request) (any, error) {
	var in struct {
		Collection, Format, Content string
		Enabled                     bool
	}
	if q.decode(&in) != nil || !shortName.MatchString(in.Collection) {
		return nil, bad
	}
	entries, e := supportai.ParseQA(in.Format, in.Content)
	if e != nil {
		return nil, api.Error{Code: "ai_import"}
	}
	e = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		for _, item := range entries {
			if err := saveKnowledge(q, tx, id(), api.KnowledgeDocument{Collection: in.Collection, Name: item.Question, Body: item.Answer, Source: strings.TrimSpace("问答 " + item.Category), Enabled: in.Enabled}, true); err != nil {
				return err
			}
		}
		_, err := tx.Exec(q, `UPDATE audit_events SET target=$2,reason='import' WHERE id=$1`, q.auditID, in.Collection)
		return err
	})
	return map[string]int{"imported": len(entries)}, e
}

func (s *Server) aiRetrieve(q *request) (any, error) {
	var in struct {
		Collection, Question, Mode string
		Limit                      int
	}
	if q.decode(&in) != nil || in.Limit < 1 || in.Limit > 20 || !aiText(in.Question, 1, 1000) || in.Collection != "" && !shortName.MatchString(in.Collection) {
		return nil, bad
	}
	if !s.throttle(q.r, "retrieve-"+q.staff.ID, 60) {
		return nil, api.Error{Code: "retry_later"}
	}
	var selection []string
	if in.Collection != "" {
		selection = []string{in.Collection}
	}
	if in.Mode != "" && in.Mode != "bm25" && in.Mode != "configured" {
		return nil, bad
	}
	ctx, cancel := context.WithTimeout(q, 15*time.Second)
	defer cancel()
	return s.aiMatches(ctx, q, in.Question, selection, in.Limit, in.Mode == "configured")
}
