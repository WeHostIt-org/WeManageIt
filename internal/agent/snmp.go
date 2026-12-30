package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/probe"
	"wemanageit/internal/snmp"
)

// Reading devices on this server's network over SNMP: on a schedule from
// the collection settings (observe.go), and once for Read Now. It needs
// -uptime, whose Status monitors may already read any device over SNMP.

const maxSNMPDevices = 200

var errSNMPOff = errors.New("This agent does not read other devices. Turn on Uptime Checks (-uptime) in Change Agent Options.")

// readDevice reads one device within its time.
func (c *Client) readDevice(ctx context.Context, d snmp.Device) (snmp.Reading, error) {
	if !c.config.Uptime {
		return snmp.Reading{}, errSNMPOff
	}
	ctx, cancel := context.WithTimeout(ctx, d.Timeout())
	defer cancel()
	dial := net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		a, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if ip := a.Addr().Unmap(); probe.IsMetadata(ip) || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ip == netip.AddrFrom4([4]byte{255, 255, 255, 255}) {
			return errors.New("this address is not a device's")
		}
		return nil
	}}
	conn, err := dial.DialContext(ctx, "udp", d.Address)
	if err != nil {
		return snmp.Reading{}, err
	}
	defer conn.Close()
	return snmp.Collect(ctx, conn, d)
}

// snmpLoop reads a device every interval.
func (o *observer) snmpLoop(ctx context.Context, d snmp.Device) {
	tick := time.NewTicker(time.Duration(d.Interval) * time.Second)
	defer tick.Stop()
	for {
		at := o.now()
		r, err := o.c.readDevice(ctx, d)
		if ctx.Err() != nil {
			return
		}
		res := agentprotocol.ScrapeResult{Job: agentprotocol.SNMPJob + d.ID, Instance: d.Address, Text: r.Text, Notes: r.Notes, Millis: at.UnixMilli()}
		if err != nil {
			res.Error = err.Error()
		}
		o.buf.addScrape(res)
		o.notify()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// snmpRead answers a SNMPReadTask.
func (c *Client) snmpRead(ctx context.Context, task agentprotocol.Task, out *resultWriter) error {
	var d snmp.Device
	if json.Unmarshal(task.Body, &d) != nil {
		return errors.New("Invalid SNMP device")
	}
	if err := d.Check(); err != nil {
		return err
	}
	r, err := c.readDevice(ctx, d)
	if err != nil {
		return err
	}
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	out.header.Set("Content-Type", "application/json")
	_, err = out.Write(body)
	return err
}
