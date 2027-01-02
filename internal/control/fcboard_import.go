package control

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"fastcat.local/platform/internal/strictjson"
	"github.com/jackc/pgx/v5"
)

//go:embed fcboard.sql
var fcboardSchema string

// EnableDataImport uses a platform-specific key, never the old gateway secret.
func (s *Server) EnableDataImport() {
	mac := hmac.New(sha256.New, s.Key.Seed())
	mac.Write([]byte("fastcat/fcboard/data-import/v1"))
	s.FCBoard = &FCBoardBridge{DataOnly: true, Key: mac.Sum(nil)}
	s.MigrationOnly = true
}

func (b *FCBoardBridge) dataOnly() bool  { return b != nil && b.DataOnly && len(b.Key) == 32 }
func (b *FCBoardBridge) canImport() bool { return b.dataOnly() || b.hasGateway() }

// FCBoardBridge requires explicit configuration for legacy traffic. Enabling legacy HTTP routes
// is a separate decision from permitting the import.
type FCBoardBridge struct {
	Key             []byte
	DataOnly        bool
	GatewayKey      []byte
	Until           int64
	Payments        map[string]FCBoardEPay
	PublicOrigin    string
	MemberURL       string
	Renderer        *FCBoardRenderer
	RequireSettings bool
	AcceptOldLinks  bool
	NodeLinks       map[int64]FCBoardNodeLink
}

func (b *FCBoardBridge) enabled() bool {
	return b != nil && len(b.Key) == 32 && b.Until > time.Now().Unix()
}

type FCBoardSnapshot struct {
	DataOnly  bool              `json:"data_only,omitempty"`
	Handoff   *FCBoardHandoff   `json:"handoff,omitempty"`
	Community *FCBoardCommunity `json:"community,omitempty"`
	Version   int               `json:"version"`
	Source    string            `json:"source"`
	Captured  int64             `json:"captured"`
	Users     []FCBoardUser     `json:"users"`
	Sessions  []FCBoardSession  `json:"sessions"`
	Rights    *FCBoardRights    `json:"rights,omitempty"`
	Finance   *FCBoardFinance   `json:"finance,omitempty"`
	Nodes     []FCBoardNode     `json:"nodes,omitempty"`
	Gateway   *FCBoardGateway   `json:"gateway,omitempty"`
	Traffic   *FCBoardTraffic   `json:"traffic,omitempty"`
}
type FCBoardUser struct {
	ID               int64  `json:"id"`
	AvatarPath       string `json:"avatar_path,omitempty"`
	avatar           []byte
	Email            string `json:"email"`
	UUID             string `json:"uuid"`
	SubscriptionHash string `json:"subscription_sha256"`
	Hash             string `json:"password"`
	Algo             string `json:"password_algo"`
	Salt             string `json:"password_salt"`
	Banned           bool   `json:"banned"`
	Admin            bool   `json:"is_admin"`
	Staff            bool   `json:"is_staff"`
	Deleted          int64  `json:"deleted_at"`
	Created          int64  `json:"created_at"`
}
type FCBoardSession struct {
	User    int64  `json:"user_id"`
	Digest  string `json:"auth_sha256"`
	Expires int64  `json:"expires"`
	Revoked bool   `json:"revoked"`
	Device  string `json:"device_ref,omitempty"`
}
type FCBoardReport struct {
	verifiedChecks int
	PendingFCP     int   `json:"pending_fcp_groups,omitempty"`
	NativeBindings int   `json:"native_bindings,omitempty"`
	ChangedGroups  int   `json:"confirmed_group_changes,omitempty"`
	Invitations    int   `json:"invitations,omitempty"`
	InviteCodes    int   `json:"invite_codes,omitempty"`
	AvatarFiles    int   `json:"avatar_files,omitempty"`
	Avatars        int   `json:"avatars,omitempty"`
	MaxMemberID    int64 `json:"max_member_id,omitempty"`
	Shares         int   `json:"settled_commission_rows,omitempty"`
	Rewards        int   `json:"historical_rewards,omitempty"`
	Coupons        int   `json:"coupon_history,omitempty"`
	ActiveCoupons  int   `json:"carried_coupons,omitempty"`
	GiftCards      int   `json:"giftcards,omitempty"`
	ActiveGifts    int   `json:"carried_gifts,omitempty"`
	Redeemed       int   `json:"gift_redemptions,omitempty"`
	Articles       int   `json:"articles,omitempty"`
	ReviewArticles int   `json:"restricted_articles,omitempty"`
	Tickets        int   `json:"tickets,omitempty"`
	Messages       int   `json:"support_messages,omitempty"`

	DeviceRows       int            `json:"legacy_devices,omitempty"`
	DeviceSlots      int            `json:"occupied_slots,omitempty"`
	DeviceOverrides  int            `json:"gateway_overrides,omitempty"`
	TrafficDays      int            `json:"traffic_day_rows,omitempty"`
	MeterBarriers    int            `json:"reconciled_nodes,omitempty"`
	OldReceipts      int            `json:"applied_batches,omitempty"`
	Nodes            int            `json:"legacy_nodes,omitempty"`
	Settlements      int            `json:"settlements,omitempty"`
	SettlementCents  int64          `json:"settlement_cents,omitempty"`
	Orders           int            `json:"orders,omitempty"`
	Credited         int            `json:"credited_orders,omitempty"`
	OpenPayments     int            `json:"unsettled_payments,omitempty"`
	Ledger           int            `json:"ledger_entries,omitempty"`
	ArchivedEntries  int            `json:"archived_entries,omitempty"`
	HeldEntries      int            `json:"unsettled_entries,omitempty"`
	Bank             int64          `json:"balance_cents,omitempty"`
	Commission       int64          `json:"commission_cents,omitempty"`
	Paid             int64          `json:"channel_paid_cents,omitempty"`
	Plans            int            `json:"plans,omitempty"`
	ReplacedPlans    int            `json:"replaced_plans,omitempty"`
	ReplacedGroups   int            `json:"replaced_groups,omitempty"`
	ReplacedArticles int            `json:"replaced_articles,omitempty"`
	Groups           int            `json:"groups,omitempty"`
	Rights           int            `json:"entitlements,omitempty"`
	Permanent        int            `json:"permanent,omitempty"`
	Unlimited        int            `json:"unlimited_devices,omitempty"`
	ReviewPlans      int            `json:"review_plans,omitempty"`
	Users            int            `json:"users"`
	Suspended        int            `json:"suspended"`
	Deleted          int            `json:"deleted"`
	Replaced         int            `json:"replaced,omitempty"`
	RetiredStaff     int            `json:"retired_staff,omitempty"`
	Managers         int            `json:"managers,omitempty"`
	LoginManagers    int            `json:"login_managers,omitempty"`
	Operators        int            `json:"operators_for_review"`
	Recover          int            `json:"requires_recovery"`
	Accepted         int            `json:"sessions"`
	Dropped          int            `json:"discarded_sessions"`
	Replay           bool           `json:"already_applied"`
	Issues           []FCBoardIssue `json:"issues,omitempty"`
}
type FCBoardIssue struct {
	ID   int64  `json:"legacy_id"`
	Code string `json:"code"`
}

func (r *FCBoardReport) issue(id int64, code string) {
	if len(r.Issues) < 100 {
		r.Issues = append(r.Issues, FCBoardIssue{id, code})
	}
}

var (
	ErrFCBoardConflict = errors.New("FCBoard snapshot requires review")
	fcName             = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,62}$`)
	fcUUID             = regexp.MustCompile(`^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)
	fcHash             = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func DecodeFCBoard(r io.Reader) (FCBoardSnapshot, error) {
	var x FCBoardSnapshot
	const maxInput = 64 << 20
	raw, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	if err != nil || strictjson.Decode(raw, &x, maxInput) != nil || x.Users == nil || x.Sessions == nil {
		return FCBoardSnapshot{}, errors.New("invalid FCBoard input or size exceeds 64 MiB")
	}
	return x, nil
}

type fcImport struct {
	shares map[string]FCBoardShare
	bypass map[string]bool
	context.Context
	tx       pgx.Tx
	bridge   *FCBoardBridge
	data     *FCBoardSnapshot
	accounts map[int64]string
	report   *FCBoardReport
	plans    map[int64]FCBoardPlan
	planKeys map[int64]string
	groups   map[int64]string
}

func (s *Server) ImportFCBoard(ctx context.Context, data *FCBoardSnapshot, commit bool) (FCBoardReport, error) {
	var report FCBoardReport
	if (!s.FCBoard.enabled() && !s.FCBoard.dataOnly()) || data == nil || data.Version != 1 || !fcName.MatchString(data.Source) ||
		data.Captured <= 0 || data.Captured > time.Now().Unix()+60 || len(data.Users) == 0 {
		return report, errors.New("invalid snapshot metadata or inactive migration bridge")
	}
	tx, err := s.DB.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return report, err
	}
	defer tx.Rollback(context.Background())
	report, err = s.stageFCBoard(ctx, tx, data)
	if err != nil || report.Replay {
		return report, err
	}
	if !commit {
		return report, tx.Rollback(ctx)
	}
	return report, commitFCBoard(ctx, tx)
}

func (s *Server) stageFCBoard(ctx context.Context, tx pgx.Tx, data *FCBoardSnapshot) (FCBoardReport, error) {
	var report FCBoardReport
	if data.DataOnly != s.FCBoard.dataOnly() || data.DataOnly && (len(data.Nodes) != 0 || len(data.Sessions) != 0 || data.Gateway == nil || len(data.Gateway.Sessions) != 0 || data.Handoff == nil || !data.Handoff.Direct) {
		return report, ErrFCBoardConflict
	}
	fingerprint, err := s.FCBoard.snapshotStamp(data)
	if err != nil {
		return report, err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(62381109)"); err != nil {
		return report, err
	}
	var previous string
	err = tx.QueryRow(ctx, "SELECT fingerprint,result FROM fcboard_import WHERE source=$1", data.Source).Scan(&previous, &report)
	if err == nil {
		if previous != fingerprint {
			return FCBoardReport{}, ErrFCBoardConflict
		}
		report.Replay = true
		return report, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return report, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fcboard_import(source,fingerprint,captured,result,numbers_applied) VALUES($1,$2,$3,'{}',true)`, data.Source, fingerprint, data.Captured); err != nil {
		return report, err
	}
	job := &fcImport{Context: ctx, tx: tx, bridge: s.FCBoard, data: data, accounts: map[int64]string{}, report: &report,
		plans: map[int64]FCBoardPlan{}, planKeys: map[int64]string{}, groups: map[int64]string{}}
	for _, step := range []func() error{job.importCatalog, job.importIdentities, job.importRights, job.importInvites, job.importFinance, job.settleDirect, job.importFCNodes, job.importMeters, job.importGateway, job.importBenefits, job.importContent, job.importBindings} {
		if err = step(); err != nil {
			return report, err
		}
		if len(report.Issues) > 0 {
			return report, ErrFCBoardConflict
		}
	}
	if err = restoreFCBoardCredit(ctx, tx); err != nil {
		return report, err
	}
	if _, err = tx.Exec(ctx, "UPDATE fcboard_import SET result=$2 WHERE source=$1", data.Source, report); err != nil {
		return report, err
	}
	if data.Handoff != nil {
		audit, e := s.checkFCBoard(ctx, tx, data, fingerprint)
		if e != nil {
			return report, e
		}
		report.verifiedChecks = audit.Checks
		if !audit.Passed {
			for _, name := range audit.Failures {
				report.issue(0, "reconcile_"+name)
			}
			return report, ErrFCBoardConflict
		}
	}
	return report, nil
}

func (job *fcImport) importIdentities() error {
	x, tx, r := job.data, job.tx, job.report
	if err := job.replaceIdentities(); err != nil {
		return err
	}
	keys := map[string]bool{}
	blocked := map[int64]bool{}
	if _, err := tx.Exec(job, `INSERT INTO plans(id,name,device_limit,quota) VALUES('未开通','未开通',3,1) ON CONFLICT DO NOTHING`); err != nil {
		return err
	}
	for _, u := range x.Users {
		r.Users++
		addr := email(u.Email)
		uid := id()
		if u.ID < 1 || u.ID >= fcMaxValue || u.Created < 0 || u.Created > x.Captured || u.Deleted < 0 || u.Deleted > x.Captured || job.accounts[u.ID] != "" {
			r.issue(u.ID, "invalid_or_duplicate_id")
			continue
		}
		r.MaxMemberID = max(r.MaxMemberID, u.ID)
		if u.Deleted == 0 && u.AvatarPath != "" {
			r.AvatarFiles++
			if len(u.avatar) != 0 {
				r.Avatars++
			}
		}
		if u.Admin || u.Staff {
			r.Operators++
		}
		disabled := u.Banned || u.Deleted > 0
		if disabled {
			r.Suspended++
			blocked[u.ID] = true
		}
		if u.Deleted > 0 {
			r.Deleted++
			addr = fmt.Sprintf("deleted-%s@migration.invalid", uid)
			u.UUID, u.SubscriptionHash, u.Hash = "", "", ""
		} else if addr == "" || !fcUUID.MatchString(u.UUID) || u.SubscriptionHash != "" && !fcHash.MatchString(u.SubscriptionHash) {
			r.issue(u.ID, "invalid_email_uuid_or_subscription")
			continue
		}
		var conflict bool
		if err := tx.QueryRow(job, `SELECT EXISTS(SELECT FROM accounts WHERE email=$1 UNION ALL SELECT FROM staff WHERE email=$1
     UNION ALL SELECT FROM fcboard_users WHERE legacy_uuid=$2 OR subscription_digest=$3)`, addr, u.UUID, u.SubscriptionHash).Scan(&conflict); err != nil {
			return err
		}
		if conflict || keys[addr] {
			r.issue(u.ID, "identity_collision")
			continue
		}
		keys[addr] = true
		hash, ok := job.bridge.password(u, uid)
		if !ok {
			if u.Deleted == 0 {
				r.Recover++
			}
			hash = []byte("unavailable:" + id())
		}
		if _, err := tx.Exec(job, `INSERT INTO accounts(id,email,secret,rekey,plan_id,expires,registered_at,suspended,closed_at,deleted_at,member_no,avatar)
      VALUES($1,$2,$3,$4,'未开通',0,$5,$6,$7,$7,$8,$9)`, uid, addr, hash, ok, u.Created, disabled, u.Deleted, u.ID, u.avatar); err != nil {
			return err
		}
		if _, err := tx.Exec(job, `INSERT INTO fcboard_users(source,legacy_id,account_id,legacy_uuid,subscription_digest)
      VALUES($1,$2,$3,nullif($4,''),nullif($5,''))`, x.Source, u.ID, uid, u.UUID, u.SubscriptionHash); err != nil {
			return err
		}
		if x.DataOnly && !disabled && (u.Admin || u.Staff) {
			if err := job.assignOperator(u, uid, hash, ok); err != nil {
				return err
			}
		}
		job.accounts[u.ID] = uid
	}
	if x.DataOnly && r.LoginManagers == 0 && (r.RetiredStaff > 0 || r.Managers > 0) {
		r.issue(0, "no_login_manager")
	}
	for _, session := range x.Sessions {
		uid := job.accounts[session.User]
		if session.Revoked || session.Expires <= time.Now().Unix() || blocked[session.User] {
			r.Dropped++
			continue
		}
		if uid == "" || !fcHash.MatchString(session.Digest) || session.Device != "" && !fcName.MatchString(session.Device) {
			r.issue(session.User, "invalid_session")
			continue
		}
		tag, err := tx.Exec(job, `INSERT INTO fcboard_sessions(digest,account_id,expires,device_ref) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`,
			session.Digest, uid, min(job.bridge.Until, session.Expires), strings.TrimSpace(session.Device))
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			r.issue(session.User, "session_collision")
			continue
		}
		r.Accepted++
	}
	return nil
}

func (b *FCBoardBridge) snapshotStamp(x *FCBoardSnapshot) (string, error) {
	mac := hmac.New(sha256.New, b.Key)
	mac.Write([]byte("fcboard/snapshot/v1\x00"))
	if e := json.NewEncoder(mac).Encode(x); e != nil {
		return "", e
	}
	for _, u := range x.Users {
		if len(u.avatar) > 0 {
			fmt.Fprintf(mac, "avatar/%d/%x\n", u.ID, sha256.Sum256(u.avatar))
		}
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}
