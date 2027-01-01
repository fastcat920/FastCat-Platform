package main

import (
	"math"
	"slices"
	"strings"
)

type trafficDay struct {
	Day              string
	Up, Down, Billed int64
}
type trafficReport struct {
	Quota, Used int64
	Days        []trafficDay
}
type trafficFeed struct {
	days  []trafficDay
	limit int
}

func (a *app) trafficPage(report trafficReport) page {
	days := slices.Clone(report.Days)
	slices.SortStableFunc(days, func(a, b trafficDay) int { return strings.Compare(b.Day, a.Day) })
	a.trafficList = trafficFeed{days: days}
	return a.moreTraffic()
}
func (a *app) moreTraffic() page {
	p := a.servicePage(tr("流量明细"), "profile")
	p.recordRefresh("traffic")
	feed := &a.trafficList
	p.preserveScroll = feed.limit > 0
	feed.limit = min(feed.limit+10, len(feed.days))
	if feed.limit == 0 {
		p.emptyRecords("bar_chart_outlined", serviceText("暂无流量记录"))
		return p
	}
	for _, d := range feed.days[:feed.limit] {
		start := len(p.rows)
		p.record("", recordRow(6, recordIcon("calendar_today_outlined", 16, "accent"), recordText(d.Day, 14, 500, "accent")))
		up, down := max(d.Up, 0), max(d.Down, 0)
		total := up + min(math.MaxInt64-up, down)
		var stats []recordPart
		for i, b := range []int64{up, down, total} {
			tone := []string{"blue", "success", "purple"}[i]
			icon := []string{"upload_outlined", "download_outlined", "data_usage_outlined"}[i]
			name := []string{tr("上传"), tr("下载"), tr("总计")}[i]
			label := recordRow(4, recordIcon(icon, 14, tone), recordText(name, 12, 400, tone)).aligned("center")
			stats = append(stats, recordColumn(4, label, recordText(serviceBytes(b), 14, 500, "").aligned("center")).flex())
		}
		row := recordRow(12, stats...)
		row.equal = true
		p.record("", row)
		p.recordGroup(start, 14, 12)
	}
	if feed.limit == len(feed.days) {
		p.record("", recordText(tr("仅显示近一个月的流量明细"), 12, 400, "muted").aligned("center"))
	} else {
		p.nextRecords = "moreTraffic"
	}
	return p
}
