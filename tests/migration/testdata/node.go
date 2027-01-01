// Test-only process, built in the isolated FC-Node module against its real API package.
package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"time"

	panel "github.com/fastcat920/FC-Node/api/v2board"
	"github.com/fastcat920/FC-Node/conf"
)

func main() {
	var in struct{ Host, Key, UUID string }
	if json.NewDecoder(os.Stdin).Decode(&in) != nil {
		os.Exit(2)
	}
	u, e := url.Parse(in.Host)
	if e != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" {
		os.Exit(3)
	}
	zero := 0
	c, e := panel.New(&conf.NodeConfig{APIHost: in.Host, Key: in.Key, NodeID: 71, RetryCount: &zero, Timeout: 4})
	if e != nil {
		os.Exit(4)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	n, e := c.GetNodeInfo(ctx)
	if e != nil || n == nil || n.Type != "fcn-v4" || n.Common.ServerPort != 443 || n.PushInterval != 60*time.Second {
		os.Exit(5)
	}
	if next, e := c.GetNodeInfo(ctx); e != nil || next != nil {
		os.Exit(6)
	}
	users, e := c.GetUserList(ctx)
	if e != nil || len(users) != 1 || users[0].Id != 123 || users[0].Uuid != in.UUID || users[0].DeviceLimit != 0 {
		os.Exit(7)
	}
	if next, e := c.GetUserList(ctx); e != nil || next != nil {
		os.Exit(8)
	}
	if c.ReportNodeOnlineUsers(ctx, &map[int][]string{123: {"192.0.2.1", "192.0.2.1"}}) != nil {
		os.Exit(9)
	}
	for i := 0; i < 2; i++ {
		if c.ReportUserTraffic(ctx, []panel.UserTraffic{{UID: 123, Upload: 3, Download: 5}, {UID: 123, Download: 1}}, "NODELAB1234567890123456789") != nil {
			os.Exit(10)
		}
	}
}
