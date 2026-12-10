package codec

import (
	"cmp"
	"context"
	"errors"
)

// ResolveAuthoredConnector 在图层布局结束后绑定新连接线并保存当前路线的包围盒。
func (d *Document) ResolveAuthoredConnector(ctx context.Context, id ID, targets [2]*ID, magnets [2]string) error {
	n := d.nodeRef(id)
	if n == nil || n.Kind != "CONNECTOR" {
		return errors.New("连接端点要求新建的连接线")
	}
	src, err := d.readLiveConnector(ctx, id)
	if err != nil {
		return err
	}
	changes := map[string]any{}
	for i, target := range targets {
		if target == nil {
			continue
		}
		other := d.nodeRef(*target)
		if other == nil || other.Kind == "CONNECTOR" || d.connectorPage(*target) != d.connectorPage(n.Parent) {
			return errors.New("连接端点要求当前页面的图层")
		}
		magnet := cmp.Or(magnets[i], "AUTO")
		if src.line == "STRAIGHT" {
			magnet = "CENTER"
		}
		end := liveConnectorEndpoint{target: *target, bound: true, magnet: magnet}
		src.ends[i] = end
		changes[connectorEndFields[i]] = encodeConnectorEndpoint(end)
	}
	route, err := d.liveConnectorRoute(ctx, n, src)
	if err != nil {
		return err
	}
	return d.saveLiveConnectorRoute(ctx, n, route, changes)
}
