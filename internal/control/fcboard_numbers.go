package control

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// nextval/setval survive a rollback. Previews and staged writes only insert
// explicit numbers. RESTART is transactional and is deferred to confirmation.
func restartPublicNumbers(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `LOCK TABLE accounts,articles,orders,order_numbers IN SHARE ROW EXCLUSIVE MODE;
DO $$
DECLARE n bigint;
BEGIN
 SELECT coalesce(max(legacy_id),(SELECT greatest(0,max(member_no)) FROM accounts))+1 INTO n FROM fcboard_users;
 EXECUTE format('ALTER SEQUENCE %s RESTART WITH %s',pg_get_serial_sequence('accounts','member_no')::regclass,n);
 SELECT coalesce(max(number),0)+1 INTO n FROM order_numbers;
 EXECUTE format('ALTER SEQUENCE order_numbers_number_seq RESTART WITH %s',n);
 SELECT greatest(0,coalesce(max(ann_no),0))+1 INTO n FROM articles;
 EXECUTE format('ALTER SEQUENCE announcement_numbers RESTART WITH %s',n);
 SELECT greatest(0,coalesce(max(guide_no),0))+1 INTO n FROM articles;
 EXECUTE format('ALTER SEQUENCE guide_numbers RESTART WITH %s',n);
END $$;`)
	return err
}

func commitFCBoard(ctx context.Context, tx pgx.Tx) error {
	if err := restartPublicNumbers(ctx, tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// One-time upgrade for data-only batches written before explicit numbering.
// Do not run the importer or rewrite financial documents, session keys or
// invitation relationships. A later deliberate rotation must remain in force.
func upgradeFCBoardNumbers(ctx context.Context, tx pgx.Tx) error {
	rows, err := tx.Query(ctx, `SELECT source FROM fcboard_import WHERE NOT numbers_applied AND source LIKE 'fcboard-data-%' ORDER BY imported_at`)
	if err != nil {
		return err
	}
	sources, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(sources) == 0 {
		return err
	}
	if _, err := tx.Exec(ctx, "SET LOCAL fastcat.announcement_editor='active'"); err != nil {
		return err
	}
	for _, source := range sources {
		var collisions []string
		var captured int64
		err = tx.QueryRow(ctx, `SELECT captured,ARRAY(SELECT a.id FROM accounts a JOIN fcboard_users u ON u.legacy_id=a.member_no
 WHERE u.source=$1 AND NOT EXISTS(SELECT FROM fcboard_users z WHERE z.source=$1 AND z.account_id=a.id) ORDER BY a.id)
 FROM fcboard_import WHERE source=$1`, source).Scan(&captured, &collisions)
		if err != nil {
			return err
		}
		if len(collisions) > 0 {
			if _, err = tx.Exec(ctx, "UPDATE staff SET enabled=false,revision=revision+1 WHERE account_id=ANY($1)", collisions); err != nil {
				return err
			}
			if err = retireReplacedMembers(ctx, tx, collisions, captured); err != nil {
				return err
			}
		}
		for _, statement := range []string{
			`WITH staged AS (SELECT u.account_id,least(0,(SELECT min(member_no) FROM accounts))-row_number() OVER(ORDER BY u.legacy_id) n
 FROM fcboard_users u WHERE u.source=$1)
 UPDATE accounts a SET member_no=s.n FROM staged s WHERE a.id=s.account_id`,
			`UPDATE accounts a SET member_no=u.legacy_id FROM fcboard_users u WHERE u.source=$1 AND u.account_id=a.id`,
			`UPDATE staff s SET name='成员 '||u.legacy_id FROM fcboard_users u
 WHERE u.source=$1 AND s.account_id=u.account_id AND s.name='成员 '||left(u.account_id,8)`,
			`DELETE FROM fcboard_invites i USING accounts a WHERE i.source=$1 AND i.account_id=a.id
 AND (NOT i.active OR i.code<>i.canonical OR i.code<>a.invite_code OR a.closed_at<>0)`,
			`UPDATE articles a SET guide_no=-a.guide_no,ann_no=-a.ann_no FROM fcboard_articles f WHERE f.source=$1 AND f.article_id=a.id`,
			// A page created on the destination may already own an incoming
			// number. Preserve its edit history as an unpublished draft.
			`WITH displaced AS (
 SELECT a.id, greatest((SELECT max(legacy_id) FROM fcboard_articles WHERE source=$1),
 (SELECT max(greatest(abs(guide_no),abs(ann_no))) FROM articles))+row_number() OVER (ORDER BY a.id) AS n
 FROM articles a JOIN fcboard_articles f ON f.source=$1 AND f.kind=a.kind
 AND f.legacy_id=coalesce(a.guide_no,a.ann_no))
 UPDATE articles a SET published=false,ann_live=NULL,revision=revision+1,
 guide_no=CASE WHEN a.kind='guide' THEN d.n END,ann_no=CASE WHEN a.kind='notice' THEN d.n END
 FROM displaced d WHERE a.id=d.id`,
			`UPDATE articles a SET guide_no=CASE WHEN f.kind='guide' THEN f.legacy_id END,
 ann_no=CASE WHEN f.kind='notice' THEN f.legacy_id END FROM fcboard_articles f WHERE f.source=$1 AND f.article_id=a.id`,
			// v0.1.12 always created hidden products. Do not undo subsequent edits.
			`UPDATE products p SET config=p.config||jsonb_build_object('visible',f.original->'visible','renewable',f.original->'renewable')
 FROM fcboard_plans f JOIN fcboard_import i USING(source)
 WHERE f.source=$1 AND p.plan_id=f.plan_id AND p.updated_at=i.imported_at AND jsonb_array_length(p.config->'prices')>0`,
			`UPDATE fcboard_import SET numbers_applied=true,result=result||jsonb_build_object(
 'max_member_id',(SELECT max(legacy_id) FROM fcboard_users WHERE source=$1),
 'invite_codes',(SELECT count(*) FROM fcboard_invites WHERE source=$1)) WHERE source=$1`,
		} {
			if _, err = tx.Exec(ctx, statement, source); err != nil {
				return err
			}
		}
	}
	return restartPublicNumbers(ctx, tx)
}
