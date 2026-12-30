package probe

import (
	"context"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/snmp"
)

func init() {
	Register("snmp", checkSNMP)
	RegisterValidator("snmp", validateSNMP)
}

func validateSNMP(s *Spec) error {
	if err := need("hostname", s.Hostname); err != nil {
		return err
	}
	if err := validPort(s.Port); err != nil {
		return err
	}
	c := s.SNMP
	if c == nil {
		return errors.New("SNMP settings are required")
	}
	if !snmp.ValidOID(c.OID) {
		return fmt.Errorf("OID %q is not a numeric OID like 1.3.6.1.2.1.1.3.0", c.OID)
	}
	if err := oneOf("SNMP version", c.Version, "1", "2c", "3"); err != nil {
		return err
	}
	if s.JSONOperator != "" {
		if err := oneOf("operator", s.JSONOperator, Operators...); err != nil {
			return err
		}
	}
	return c.config().Check()
}

func (c *SNMP) config() snmp.Config {
	return snmp.Config{Version: c.Version, Community: c.Community, Username: c.Username,
		AuthProtocol: c.AuthProtocol, AuthKey: c.AuthKey, PrivProtocol: c.PrivProtocol, PrivKey: c.PrivKey}
}

// checkSNMP gets one OID and compares its value with the expected one and
// the conditions.
func checkSNMP(ctx context.Context, s *Spec, env *Env) Result {
	c := s.SNMP
	if c == nil || !snmp.ValidOID(c.OID) {
		return fail("SNMP OID is missing or not numeric")
	}
	conn, err := env.dial(ctx, s.network("udp"), s.hostPort(161))
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)

	start := time.Now()
	vars, err := snmp.New(conn, c.config()).Get(ctx, c.OID)
	latency := time.Since(start)
	if err != nil {
		return fail("%s", netErrText(err))
	}
	if len(vars) == 0 {
		return fail("SNMP answer has no value")
	}
	value, err := vars[0].Text()
	if err != nil {
		return fail("%v", err)
	}
	r := snmpJudge(s, value)
	r.Latency = latency
	return r
}

// snmpJudge compares a value with the expected value and the conditions.
func snmpJudge(s *Spec, value string) Result {
	if s.ExpectedValue != "" {
		op := s.JSONOperator
		if op == "" {
			op = "=="
		}
		held, err := compare(value, op, s.ExpectedValue)
		if err != nil {
			return fail("value %s: %v", value, err)
		}
		if !held {
			return fail("value %s, expected %s %s", value, op, s.ExpectedValue)
		}
	}
	held, err := matchConditions(s.Conditions, map[string][]string{"value": {value}})
	if err != nil {
		return fail("value %s: %v", value, err)
	}
	if !held {
		return fail("value %s does not meet the conditions", value)
	}
	return ok("value %s", value)
}
