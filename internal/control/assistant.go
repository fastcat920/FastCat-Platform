package control

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"fastcat.local/platform/api"
	"fastcat.local/platform/internal/supportai"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

//go:embed assistant.sql
var assistantSchema string

func (s *Server) assistantRoutes(m *http.ServeMux) {
	for pattern, handler := range map[string]reply{
		"GET /v1/admin/support/ai/impact/{kind}/{id}": s.aiImpact,
		"POST /v1/admin/support/ai/usage":             s.aiUsageHistory,
		"GET /v1/admin/support/ai/catalog":            s.aiCatalog,
		"GET /v1/admin/support/ai/options":            s.aiOptions,
		"GET /v1/admin/support/ai/knowledge":          s.aiKnowledge,
		"GET /v1/admin/support/ai/documents/{id}":     s.aiReadDocument,
		"POST /v1/admin/support/ai/providers":         s.aiProvider,
		"POST /v1/admin/support/ai/discover":          s.aiDiscover,
		"POST /v1/admin/support/ai/models":            s.aiModel,
		"POST /v1/admin/support/ai/test":              s.aiTest,
		"POST /v1/admin/support/ai/agents":            s.aiAgent,
		"POST /v1/admin/support/ai/collections":       s.aiCollection,
		"POST /v1/admin/support/ai/documents":         s.aiDocument,
		"POST /v1/admin/support/ai/import":            s.aiImport,
		"POST /v1/admin/support/ai/source":            s.aiSource,
		"POST /v1/admin/support/ai/index":             s.aiIndex,
		"POST /v1/admin/support/ai/retrieve":          s.aiRetrieve,
		"POST /v1/admin/support/ai/debug":             s.aiGenerate,
		"POST /v1/admin/support/ai/draft":             s.aiGenerate,
		"POST /v1/admin/support/ai/remove":            s.aiRemove,
	} {
		m.HandleFunc(pattern, s.wrap(handler, "admin"))
	}
}

const aiAgentSelect = `SELECT a.id,a.revision,a.name,a.profession,a.description,a.instructions,a.model,coalesce(a.fallback,'') AS fallback,a.scope,
 ARRAY(SELECT b.collection FROM support_ai_bindings b WHERE b.agent=a.id ORDER BY b.collection) AS collections,
 a.detail,a.markdown,a.datetime,a.enabled,a.autonomous,a.business,a.dialogue FROM support_ai_agents a`

func (s *Server) aiCatalog(q *request) (any, error) {
	// Use an explicit projection even for managers: the provider secret must never leave the server.
	data := map[string]json.RawMessage{}
	err := pgx.BeginTxFunc(q, s.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		for key, sql := range map[string]string{
			"providers":   `SELECT id,revision,name,protocol,endpoint,enabled,octet_length(secret)>0 AS configured FROM support_ai_providers ORDER BY name`,
			"models":      `SELECT id,revision,provider,name,model,kind,enabled,is_default AS "default",max_tokens,input_rate,output_rate,daily_budget FROM support_ai_models ORDER BY kind,is_default DESC,name,id`,
			"agents":      aiAgentSelect + " ORDER BY a.name",
			"collections": aiCollectionsSQL + " ORDER BY c.name",
			"usage":       `SELECT provider,model,purpose,success,input_tokens AS input,output_tokens AS output,duration,at,reason,cost FROM support_ai_usage ORDER BY seq DESC LIMIT 100`,
		} {
			rows, e := projection(q, tx, sql)
			if e != nil {
				return e
			}
			data[key] = rows
		}
		return nil
	})
	return data, err
}

// Only names and descriptions of usable agents are visible to a serving employee.
func (s *Server) aiOptions(q *request) (any, error) {
	return projection(q, s.DB, `SELECT a.id,a.revision,a.name,a.description FROM support_ai_agents a
 WHERE a.enabled AND EXISTS (SELECT FROM support_ai_models m JOIN support_ai_providers p ON p.id=m.provider
 WHERE m.id IN (a.model,a.fallback) AND m.enabled AND p.enabled AND m.kind='chat') ORDER BY a.name`)
}

func aiText(v string, min, max int) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(v))
	return n >= min && n <= max && !strings.ContainsRune(v, 0)
}

var aiTables = map[string]string{
	"provider": "support_ai_providers", "model": "support_ai_models", "agent": "support_ai_agents",
	"collection": "support_ai_collections", "document": "support_ai_docs",
}

// Keep default changes, resource bindings and their revisions atomic. Never hold
// a database transaction open across a model call or website fetch.
func (s *Server) aiChange(q *request, kind string, rec api.AIRecord, write func(pgx.Tx, string) error) (any, error) {
	table, ok := aiTables[kind]
	if !ok || rec.Revision < 0 || (rec.ID == "") != (rec.Revision == 0) || (rec.ID != "" && !shortName.MatchString(rec.ID)) {
		return nil, bad
	}
	e := pgx.BeginFunc(q, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q, `SELECT pg_advisory_xact_lock(62381176)`); err != nil {
			return err
		}
		if rec.ID == "" {
			rec.ID = id()
		} else {
			var version int64
			if err := tx.QueryRow(q, "SELECT revision FROM "+table+" WHERE id=$1 FOR UPDATE", rec.ID).Scan(&version); err != nil {
				return err
			}
			if rec.Revision != version {
				return conflict
			}
		}
		if err := write(tx, rec.ID); err != nil {
			return err
		}
		rec.Revision++
		_, err := tx.Exec(q, `UPDATE audit_events SET target=$2,reason=$3 WHERE id=$1`, q.auditID, rec.ID, kind)
		return err
	})
	var pg *pgconn.PgError
	if errors.As(e, &pg) && pg.Code == "23503" {
		return nil, api.Error{Code: "ai_referenced"}
	}
	return rec, e
}

func (s *Server) aiRemove(q *request) (any, error) {
	var in struct {
		api.AIRecord
		Kind string `json:"kind"`
	}
	if q.decode(&in) != nil || in.ID == "" {
		return nil, bad
	}
	return s.aiChange(q, in.Kind, in.AIRecord, func(tx pgx.Tx, key string) error {
		_, err := tx.Exec(q, "DELETE FROM "+aiTables[in.Kind]+" WHERE id=$1", key)
		return err
	})
}

func (s *Server) aiCipher() cipher.AEAD {
	mac := hmac.New(sha256.New, s.Key.Seed())
	mac.Write([]byte("FastCat support provider credentials v1"))
	block, _ := aes.NewCipher(mac.Sum(nil))
	aead, _ := cipher.NewGCMWithRandomNonce(block)
	return aead
}

func aiBinding(key, protocol, endpoint string) []byte {
	return []byte(key + "\x00" + protocol + "\x00" + endpoint)
}

func (s *Server) aiProvider(q *request) (any, error) {
	var v struct {
		api.AIProvider
		ConfirmImpact string `json:"confirm_impact,omitempty"`
		Key           string `json:"key"`
		InitialModel  string `json:"initial_model"`
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	v.Name = strings.TrimSpace(v.Name)
	v.Endpoint = strings.TrimRight(strings.TrimSpace(v.Endpoint), "/")
	v.Key = strings.TrimSpace(v.Key)
	v.InitialModel = strings.TrimSpace(v.InitialModel)
	if v.InitialModel != "" && (v.ID != "" || !aiText(v.InitialModel, 1, 100) || strings.ContainsAny(v.InitialModel, " \t\n\r")) {
		return nil, bad
	}
	if !aiText(v.Name, 1, 80) || !slices.Contains([]string{"openai", "anthropic"}, v.Protocol) || len(v.Key) > 4096 || strings.ContainsAny(v.Key, "\n\r\x00") {
		return nil, bad
	}
	if !supportai.PublicURL(v.Endpoint, true) {
		return nil, api.Error{Code: "ai_url"}
	}
	return s.aiChange(q, "provider", v.AIRecord, func(tx pgx.Tx, key string) error {
		if v.ID != "" && !v.Enabled {
			if err := confirmAIStop(q, tx, "provider", key, v.ConfirmImpact); err != nil {
				return err
			}
		}
		var secret []byte
		if v.ID != "" {
			var endpoint, protocol string
			if err := tx.QueryRow(q, `SELECT endpoint,protocol,secret FROM support_ai_providers WHERE id=$1`, key).Scan(&endpoint, &protocol, &secret); err != nil {
				return err
			}
			if protocol != v.Protocol {
				return api.Error{Code: "ai_protocol"}
			}
			if endpoint != v.Endpoint && v.Key == "" {
				return api.Error{Code: "ai_key"}
			}
		}
		if v.Key != "" {
			secret = s.aiCipher().Seal(nil, nil, []byte(v.Key), aiBinding(key, v.Protocol, v.Endpoint))
		}
		if len(secret) == 0 {
			return api.Error{Code: "ai_key"}
		}
		_, e := tx.Exec(q, `INSERT INTO support_ai_providers(id,name,protocol,endpoint,secret,enabled) VALUES($1,$2,$3,$4,$5,$6)
   ON CONFLICT(id) DO UPDATE SET name=$2,endpoint=$4,secret=$5,enabled=$6,revision=support_ai_providers.revision+1`, key, v.Name, v.Protocol, v.Endpoint, secret, v.Enabled)
		if e == nil && v.InitialModel != "" {
			_, e = tx.Exec(q, `INSERT INTO support_ai_models(id,provider,name,model,kind,enabled,is_default,max_tokens)
 VALUES($1,$2,$3,$3,'chat',true,$4 AND NOT EXISTS(SELECT 1 FROM support_ai_models WHERE kind='chat' AND is_default),1024)`, id(), key, v.InitialModel, v.Enabled)
		}
		return e
	})
}

func (s *Server) aiModel(q *request) (any, error) {
	var v struct {
		api.AIModel
		ConfirmImpact string `json:"confirm_impact,omitempty"`
	}
	if q.decode(&v) != nil {
		return nil, bad
	}
	v.Name = strings.TrimSpace(v.Name)
	v.Model = strings.TrimSpace(v.Model)
	if !aiText(v.Name, 1, 100) || !aiText(v.Model, 1, 200) || !shortName.MatchString(v.Provider) || !slices.Contains([]string{"chat", "embedding"}, v.Kind) || v.Default && !v.Enabled || strings.ContainsAny(v.Model, "\n\r\t ") {
		return nil, bad
	}
	if v.InputRate < 0 || v.OutputRate < 0 || v.DailyBudget < 0 || v.InputRate > 1e6 || v.OutputRate > 1e6 || v.DailyBudget > 1e6 || (v.DailyBudget > 0 && v.InputRate+v.OutputRate == 0) {
		return nil, bad
	}
	if v.Kind == "embedding" {
		v.MaxTokens = 0
	} else if v.MaxTokens < 1 || v.MaxTokens > 32768 {
		return nil, bad
	}
	return s.aiChange(q, "model", v.AIRecord, func(tx pgx.Tx, key string) error {
		if v.ID != "" && !v.Enabled {
			if err := confirmAIStop(q, tx, "model", key, v.ConfirmImpact); err != nil {
				return err
			}
		}
		var protocol string
		var online bool
		if e := tx.QueryRow(q, "SELECT protocol,enabled FROM support_ai_providers WHERE id=$1", v.Provider).Scan(&protocol, &online); e != nil {
			return e
		}
		if v.Kind == "embedding" && protocol != "openai" {
			return api.Error{Code: "ai_protocol"}
		}
		if v.Default && !online {
			return api.Error{Code: "ai_disabled"}
		}
		if v.ID != "" {
			var kind, provider string
			if e := tx.QueryRow(q, "SELECT kind,provider FROM support_ai_models WHERE id=$1", key).Scan(&kind, &provider); e != nil {
				return e
			}
			if kind != v.Kind || provider != v.Provider {
				return bad
			}
		}
		if v.Default {
			if _, e := tx.Exec(q, "UPDATE support_ai_models SET is_default=false,revision=revision+1 WHERE kind=$1 AND is_default AND id<>$2", v.Kind, key); e != nil {
				return e
			}
		}
		_, e := tx.Exec(q, `INSERT INTO support_ai_models(id,provider,name,model,kind,enabled,is_default,max_tokens,input_rate,output_rate,daily_budget) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
   ON CONFLICT(id) DO UPDATE SET name=$3,model=$4,enabled=$6,is_default=$7,max_tokens=$8,input_rate=$9,output_rate=$10,daily_budget=$11,revision=support_ai_models.revision+1`, key, v.Provider, v.Name, v.Model, v.Kind, v.Enabled, v.Default, v.MaxTokens, v.InputRate, v.OutputRate, v.DailyBudget)
		return e
	})
}

func (s *Server) aiAgent(q *request) (any, error) {
	var a api.AIAgent
	if q.decode(&a) != nil {
		return nil, bad
	}
	a.Name = strings.TrimSpace(a.Name)
	a.Instructions = strings.TrimSpace(a.Instructions)
	d := a.Dialogue
	if d.Minutes == 0 && d == (api.DialogueSettings{}) {
		a.Dialogue = api.DialogueSettings{Turns: 10, Minutes: 30, WaitMS: 1500, MaxWaitMS: 10000, Follow: true, Compact: true}
	} else if d.Minutes < 1 || d.Minutes > 1440 || d.Turns < 0 || d.Turns > 30 || d.WaitMS < 0 || d.WaitMS > 10000 || d.MaxWaitMS < d.WaitMS || d.MaxWaitMS > 30000 {
		return nil, bad
	}
	if !aiText(a.Name, 1, 80) || !aiText(a.Profession, 0, 120) || !aiText(a.Description, 0, 500) || !aiText(a.Instructions, 1, 10000) ||
		!shortName.MatchString(a.Model) || a.Fallback == a.Model || !slices.Contains([]string{"all", "selected", "none"}, a.Scope) ||
		!slices.Contains([]string{"auto", "concise", "standard", "detailed"}, a.Detail) ||
		(a.Scope == "selected") != (len(a.Collections) > 0) || len(a.Collections) > 100 {
		return nil, bad
	}
	return s.aiChange(q, "agent", a.AIRecord, func(tx pgx.Tx, key string) error {
		for _, model := range []string{a.Model, a.Fallback} {
			if model == "" {
				continue
			}
			var ok bool
			if err := tx.QueryRow(q, `SELECT EXISTS(SELECT FROM support_ai_models m JOIN support_ai_providers p ON p.id=m.provider WHERE m.id=$1 AND m.kind='chat' AND (NOT $2 OR (m.enabled AND p.enabled)))`, model, a.Enabled).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return api.Error{Code: "ai_disabled"}
			}
		}
		_, e := tx.Exec(q, `INSERT INTO support_ai_agents(id,name,profession,description,instructions,model,fallback,scope,detail,markdown,datetime,enabled,autonomous,business,dialogue)
   VALUES($1,$2,$3,$4,$5,$6,nullif($7,''),$8,$9,$10,$11,$12,$13,$14,$15)
   ON CONFLICT(id) DO UPDATE SET name=$2,profession=$3,description=$4,instructions=$5,model=$6,fallback=nullif($7,''),scope=$8,detail=$9,markdown=$10,datetime=$11,enabled=$12,autonomous=$13,business=$14,dialogue=$15,revision=support_ai_agents.revision+1`,
			key, a.Name, a.Profession, a.Description, a.Instructions, a.Model, a.Fallback, a.Scope, a.Detail, a.Markdown, a.Datetime, a.Enabled, a.Autonomous, a.Business, a.Dialogue)
		if e != nil {
			return e
		}
		if _, e = tx.Exec(q, "DELETE FROM support_ai_bindings WHERE agent=$1", key); e != nil {
			return e
		}
		tag, e := tx.Exec(q, `INSERT INTO support_ai_bindings(agent,collection) SELECT $1,id FROM support_ai_collections WHERE id=ANY($2::text[])`, key, a.Collections)
		if e == nil && tag.RowsAffected() != int64(len(a.Collections)) {
			return bad
		}
		return e
	})
}
