package control

import "context"

func (s *Server) IssueAnnouncement(ctx context.Context, now int64) (bool, error) {
	return s.issueAnnouncement(ctx, now)
}

func (s *Server) ScanUserNotices(ctx context.Context, n int64) error {
	return s.scanUserNotices(ctx, n)
}
func (s *Server) PollTelegram(ctx context.Context, n int64) error { return s.pollTelegram(ctx, n) }

func (s *Server) ExpandOneNotice(ctx context.Context, now int64) (bool, error) {
	return s.expandNotice(ctx, now)
}
func (s *Server) DeliverOneNotice(ctx context.Context, now int64) (bool, error) {
	return s.deliverNotice(ctx, now)
}

func (s *Server) ScanDeskNotices(ctx context.Context, n int64) error {
	return s.scanDeskNotices(ctx, n)
}

func (s *Server) ScanOpsNotices(ctx context.Context, now int64) error {
	return s.scanOpsNotices(ctx, now)
}
func (s *Server) ScanCloudNotices(ctx context.Context, now int64) error {
	return s.scanCloudNotices(ctx, now)
}
func (s *Server) ScanCertNotices(ctx context.Context, now int64) error {
	return s.scanCertNotices(ctx, now)
}

func (s *Server) ScanNoticeOffers(ctx context.Context, n int64) error { return s.scanOffers(ctx, n) }
func (s *Server) ScanNoticeDaily(ctx context.Context, n int64) error  { return s.scanDaily(ctx, n) }
