package control

import (
	"context"
	"sort"
	"strings"
	"time"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/supportai"
	"github.com/jackc/pgx/v5"
)

// Only embeddings from this exact model and provider revision can participate.
const aiVectorJoin = `
 LEFT JOIN support_ai_models m ON m.id=c.embedding AND m.kind='embedding' AND m.enabled
 LEFT JOIN support_ai_providers p ON p.id=m.provider AND p.enabled
 LEFT JOIN support_ai_vectors v ON v.document=k.document AND v.part=k.part AND v.model=m.id
   AND v.model_revision=m.revision AND v.provider_revision=p.revision `

const aiCollectionsSQL = `SELECT c.id,c.revision,c.name,c.description,c.enabled,c.auto_reply,c.mode,coalesce(c.embedding,'') AS embedding,
 stats.chunks,stats.indexed FROM support_ai_collections c
 CROSS JOIN LATERAL (
   SELECT count(*) AS chunks,count(v.document) AS indexed
   FROM support_ai_docs d JOIN support_ai_chunks k ON k.document=d.id ` + aiVectorJoin +
	` WHERE d.collection=c.id AND d.enabled
 ) stats `

var missingIndex = api.Error{Code: "ai_index"}

// Callers explicitly confirm indexing. A short, resumable batch lets the
// operator stop between calls. Never hold a DB connection while sending text.
func (s *Server) aiIndex(q *request) (any, error) {
	var in api.AIRecord
	if q.decode(&in) != nil || !shortName.MatchString(in.ID) || in.Revision < 1 {
		return nil, bad
	}
	if !s.throttle(q.r, "index-"+q.staff.ID, 120) {
		return nil, api.Error{Code: "retry_later"}
	}
	var model string
	err := s.DB.QueryRow(q, `SELECT coalesce(embedding,'') FROM support_ai_collections WHERE id=$1 AND revision=$2 AND enabled`, in.ID, in.Revision).Scan(&model)
	if err != nil {
		return nil, err
	}
	if model == "" {
		return nil, bad
	}
	c, err := s.aiConnect(q, model, "")
	if err != nil {
		return nil, err
	}
	if c.kind != "embedding" {
		return nil, bad
	}
	type part struct {
		id       string
		part     int
		revision int64
		text     string
	}
	const batchSize = 16
	rows, err := s.DB.Query(q, `SELECT d.id,k.part,d.revision,d.name||E'\n'||k.body
 FROM support_ai_chunks k JOIN support_ai_docs d ON d.id=k.document
 JOIN support_ai_collections c ON c.id=d.collection `+aiVectorJoin+`
 WHERE c.id=$1 AND c.enabled AND c.revision=$2 AND d.enabled AND v.document IS NULL
 ORDER BY d.id,k.part LIMIT $3`, in.ID, in.Revision, batchSize+1)
	if err != nil {
		return nil, err
	}
	pending, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (part, error) {
		var p part
		err := r.Scan(&p.id, &p.part, &p.revision, &p.text)
		return p, err
	})
	if err != nil {
		return nil, err
	}
	done := len(pending) <= batchSize
	pending = pending[:min(len(pending), batchSize)]
	progress := map[string]any{"done": done, "processed": len(pending)}
	if len(pending) == 0 {
		return progress, nil
	}
	texts := make([]string, len(pending))
	for i, p := range pending {
		texts[i] = p.text
	}
	ctx, cancel := context.WithTimeout(q, 16*time.Second)
	defer cancel()
	started := time.Now()
	vectors, usage, err := c.Embed(ctx, texts)
	s.aiLog(q, c, "index", started, usage, err)
	if err != nil {
		return nil, aiFailed
	}
	err = pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, `SELECT pg_advisory_xact_lock(62381176)`); err != nil {
			return err
		}
		// Any edit during the remote call invalidates that batch, including moves,
		// credential rotation, disabled documents and replacement by another model.
		for i, p := range pending {
			tag, e := tx.Exec(q, `INSERT INTO support_ai_vectors(document,part,model,model_revision,provider_revision,embedding)
    SELECT d.id,k.part,m.id,m.revision,p.revision,$1::real[]
    FROM support_ai_docs d JOIN support_ai_chunks k ON k.document=d.id
    JOIN support_ai_collections c ON c.id=d.collection JOIN support_ai_models m ON m.id=c.embedding
    JOIN support_ai_providers p ON p.id=m.provider
    WHERE d.id=$2 AND d.revision=$3 AND k.part=$4 AND d.enabled AND c.id=$5 AND c.revision=$6 AND c.enabled
    AND m.id=$7 AND m.enabled AND m.revision=$8 AND p.revision=$9 AND p.enabled
    ON CONFLICT(document,part) DO UPDATE SET model=excluded.model, model_revision=excluded.model_revision,
    provider_revision=excluded.provider_revision,embedding=excluded.embedding`, vectors[i], p.id, p.revision, p.part, in.ID, in.Revision, model, c.revision, c.providerRevision)
			if e != nil {
				return e
			}
			if tag.RowsAffected() != 1 {
				return conflict
			}
		}
		_, err := tx.Exec(q, `UPDATE audit_events SET target=$2,reason='index' WHERE id=$1`, q.auditID, in.ID)
		return err
	})
	return progress, err
}

// A nil selection means all enabled collections. An empty selection means none.
func (s *Server) aiMatches(ctx context.Context, q *request, question string, collections []string, limit int, configured bool) ([]api.KnowledgeMatch, error) {
	if collections != nil && len(collections) == 0 {
		return []api.KnowledgeMatch{}, nil
	}
	type item struct {
		hit    api.KnowledgeMatch
		vector []float32
	}
	type batch struct {
		model                      string
		revision, providerRevision int64
		items                      []item
	}
	sets := map[string]*batch{}
	var order []*batch
	rows, err := s.DB.Query(ctx, `SELECT d.id,d.name,c.name,k.part,k.body,
 CASE WHEN $2 THEN c.mode ELSE 'bm25' END, coalesce(c.embedding,''),
 coalesce(m.revision,0),coalesce(p.revision,0),CASE WHEN $2 THEN v.embedding END
 FROM support_ai_chunks k JOIN support_ai_docs d ON d.id=k.document JOIN support_ai_collections c ON c.id=d.collection `+aiVectorJoin+
		` WHERE d.enabled AND c.enabled AND ($1::text[] IS NULL OR c.id=ANY($1))
 ORDER BY d.updated DESC,d.id,k.part LIMIT 10001`, collections, configured)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keywords []api.KnowledgeMatch
	chunks, floats := 0, 0
	for rows.Next() {
		var hit api.KnowledgeMatch
		var mode, model string
		var mr, pr int64
		var vector []float32
		if err := rows.Scan(&hit.Document, &hit.Name, &hit.Collection, &hit.Chunk, &hit.Body, &mode, &model, &mr, &pr, &vector); err != nil {
			return nil, err
		}
		chunks++
		floats += len(vector)
		if chunks > 10000 || floats > 8*1024*1024 {
			return nil, api.Error{Code: "ai_scope"}
		}
		if mode != "semantic" {
			keywords = append(keywords, hit)
		}
		if mode == "bm25" {
			continue
		}
		if mr == 0 || pr == 0 {
			return nil, aiDisabled
		}
		if len(vector) == 0 {
			return nil, missingIndex
		}
		b := sets[model]
		if b == nil {
			if len(sets) >= 4 {
				return nil, api.Error{Code: "ai_scope"}
			}
			b = &batch{model: model, revision: mr, providerRevision: pr}
			sets[model] = b
			order = append(order, b)
		}
		b.items = append(b.items, item{hit, vector})
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(order) == 0 {
		return supportai.Rank(keywords, question, limit), nil
	}
	depth := max(32, limit*4)
	ranks := [][]api.KnowledgeMatch{supportai.Rank(keywords, question, depth)}
	for _, b := range order {
		c, err := s.aiConnect(q, b.model, "")
		if err != nil {
			return nil, err
		}
		if c.kind != "embedding" || c.revision != b.revision || c.providerRevision != b.providerRevision {
			return nil, missingIndex
		}
		started := time.Now()
		vectors, usage, err := c.Embed(ctx, []string{strings.TrimSpace(question)})
		s.aiLog(q, c, "retrieve", started, usage, err)
		if err != nil {
			return nil, aiFailed
		}
		semantic := []api.KnowledgeMatch{}
		for _, it := range b.items {
			score, ok := supportai.Cosine(vectors[0], it.vector)
			if !ok {
				return nil, missingIndex
			}
			if score > 0 {
				it.hit.Score = score
				semantic = append(semantic, it.hit)
			}
		}
		sort.SliceStable(semantic, func(i, j int) bool { return semantic[i].Score > semantic[j].Score })
		ranks = append(ranks, semantic[:min(len(semantic), depth)])
	}
	return supportai.Fuse(limit, ranks...), nil
}
