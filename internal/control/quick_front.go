package control

import (
	"encoding/json"
	"errors"
	"fastcat.local/platform/api"
	"fastcat.local/platform/network/service"
	"github.com/jackc/pgx/v5"
	"net"
	"strconv"
)

// Only a live, direct, managed exit can supply the forwarding endpoint.
const directSource = `SELECT l.agent_id,l.address,l.server_name,h.revision,r.spec
 FROM available_lines l JOIN path_hops h ON h.line_id=l.id AND h.pos=0 AND h.agent_id=l.agent_id
 JOIN agents a ON a.id=l.agent_id AND a.scope='exit'
 JOIN revisions r ON r.agent_id=a.id AND r.rev=h.revision
 WHERE l.id=$1 AND NOT EXISTS(SELECT 1 FROM machine_services WHERE agent_id=a.id) AND h.revision=$2 AND NOT EXISTS(SELECT 1 FROM path_hops WHERE line_id=l.id AND pos<>0)`

func provisionFront(q *request, tx pgx.Tx, agent string, raw []byte) error {
	var v directExit
	if json.Unmarshal(raw, &v) != nil || v.ID != agent || v.Source == "" {
		return bad
	}
	var exit, address, identity string
	var rev int64
	var spec []byte
	// A pending front installation must not attach to a retiring source line.
	if err := lockPlan(q, tx); err != nil {
		return err
	}
	// Serialize with manual deployments. Re-read the approved revision after locking.
	if err := tx.QueryRow(q, "SELECT id FROM agents WHERE id=(SELECT agent_id FROM lines WHERE id=$1) AND enabled FOR UPDATE", v.Source).Scan(&exit); err != nil {
		return err
	}
	err := tx.QueryRow(q, directSource, v.Source, v.Revision).Scan(&exit, &address, &identity, &rev, &spec)
	if errors.Is(err, pgx.ErrNoRows) {
		return conflict
	}
	if err != nil {
		return err
	}
	dest, err := service.Parse(spec)
	if err != nil || dest.Role != "exit" || dest.ProbeName != identity || !samePort(address, dest.Listen) || dest.Policies[v.Source].Default == "" || dest.Policies[agent].Default != "" {
		return conflict
	}
	base, err := v.spec()
	if err != nil {
		return err
	}
	parsed, err := service.Parse(base)
	if err != nil {
		return err
	}
	front, err := json.Marshal(service.Spec{Role: "front", Listen: parsed.Listen, ProbeName: identity, Endpoint: service.Endpoint{Address: address}})
	if err != nil {
		return err
	}
	dest.Policies[agent] = dest.Policies[v.Source]
	updated, err := json.Marshal(dest)
	if err != nil {
		return err
	}
	for _, data := range [][]byte{front, updated} {
		if _, err = service.Parse(data); err != nil {
			return bad
		}
	}
	if err = saveRevision(q, tx, api.Deployment{Agent: agent, Revision: 1, Spec: front}); err != nil {
		return err
	}
	if err = saveRevision(q, tx, api.Deployment{Agent: exit, Revision: rev + 1, Spec: updated}); err != nil {
		return err
	}
	// Never approve a previously stale path as a side effect.
	if _, err = tx.Exec(q, `WITH moved AS (UPDATE path_hops SET revision=revision+1 WHERE agent_id=$1 AND revision=$2 RETURNING line_id)
 UPDATE lines SET revision=revision+1 WHERE id IN (SELECT line_id FROM moved)`, exit, rev); err != nil {
		return err
	}
	if _, err = tx.Exec(q, "INSERT INTO lines(id,name,address,server_name,agent_id,rate_bp) VALUES($1,$2,$3,$4,$5,$6)", agent, v.Name, net.JoinHostPort(v.Host, strconv.Itoa(v.Port)), identity, exit, v.Rate); err != nil {
		return err
	}
	if _, err = tx.Exec(q, "INSERT INTO plan_lines(plan_id,line_id) SELECT unnest($2::text[]),$1", agent, v.Plans); err != nil {
		return err
	}
	if _, err = tx.Exec(q, "INSERT INTO line_paths(line_id,group_id) VALUES($1,$1)", agent); err != nil {
		return err
	}
	_, err = tx.Exec(q, "INSERT INTO path_hops(line_id,agent_id,pos,revision) VALUES($1,$1,0,1),($1,$2,1,$3)", agent, exit, rev+1)
	return err
}
