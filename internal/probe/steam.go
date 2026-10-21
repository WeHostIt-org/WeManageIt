package probe

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// steamAPIBase is the Steam Web API; tests point it at a fake.
var steamAPIBase = "https://api.steampowered.com"

func init() {
	Register("steam", checkSteam)
	RegisterValidator("steam", func(s *Spec) error {
		if err := need("hostname", s.Hostname); err != nil {
			return err
		}
		return validPort(s.Port)
	})
}

// steamInfo is the part of an A2S_INFO answer a monitor reports.
type steamInfo struct {
	Name, Map           string
	Players, MaxPlayers int
}

func (i steamInfo) String() string {
	return fmt.Sprintf("%s, map %s, %d/%d players", i.Name, i.Map, i.Players, i.MaxPlayers)
}

// checkSteam asks a Source/GoldSrc game server for its info with A2S_INFO,
// or, with a Steam Web API key, asks Steam's master server list whether
// the server is listed (Kuma's two modes).
func checkSteam(ctx context.Context, s *Spec, env *Env) Result {
	if s.SteamAPIKey != "" {
		return checkSteamAPI(ctx, s, env)
	}
	start := time.Now()
	conn, err := env.dial(ctx, s.network("udp"), s.hostPort(27015))
	if err != nil {
		return fail("%s", netErrText(err))
	}
	defer conn.Close()
	setConnDeadline(ctx, conn)

	req := steamInfoRequest(nil)
	buf := make([]byte, 1400*4)
	for tries := 0; tries < 3; tries++ {
		if _, err := conn.Write(req); err != nil {
			return fail("%s", netErrText(err))
		}
		n, err := conn.Read(buf)
		if err != nil {
			return fail("no answer from game server: %s", netErrText(err))
		}
		b := buf[:n]
		if len(b) < 5 {
			return fail("game server answer too short")
		}
		if !bytes.Equal(b[:4], []byte{0xff, 0xff, 0xff, 0xff}) {
			return fail("game server answered in split packets, which is not supported")
		}
		switch b[4] {
		case 'A':
			// S2C_CHALLENGE: repeat the request with the challenge.
			if len(b) < 9 {
				return fail("game server challenge too short")
			}
			req = steamInfoRequest(b[5:9])
			continue
		case 'I', 'm':
			info, err := steamParseInfo(b[4:])
			if err != nil {
				return fail("bad A2S_INFO answer: %v", err)
			}
			r := ok("%s", info)
			r.Latency = time.Since(start)
			return r
		default:
			return fail("unexpected game server answer type 0x%02x", b[4])
		}
	}
	return fail("game server kept answering with a challenge")
}

// steamInfoRequest is an A2S_INFO request, with a challenge when given.
func steamInfoRequest(challenge []byte) []byte {
	b := append([]byte{0xff, 0xff, 0xff, 0xff, 'T'}, "Source Engine Query\x00"...)
	return append(b, challenge...)
}

// steamParseInfo reads an A2S_INFO answer from its header byte on: 'I'
// (Source) or 'm' (obsolete GoldSrc).
func steamParseInfo(b []byte) (steamInfo, error) {
	var info steamInfo
	r := bytes.NewReader(b[1:])
	cstr := func() (string, error) {
		var sb strings.Builder
		for {
			c, err := r.ReadByte()
			if err != nil {
				return "", errors.New("truncated string")
			}
			if c == 0 {
				return sb.String(), nil
			}
			sb.WriteByte(c)
		}
	}
	var err error
	if b[0] == 'm' {
		if _, err = cstr(); err != nil { // address
			return info, err
		}
	} else if _, err = r.ReadByte(); err != nil { // protocol
		return info, errors.New("truncated")
	}
	if info.Name, err = cstr(); err != nil {
		return info, err
	}
	if info.Map, err = cstr(); err != nil {
		return info, err
	}
	for range 2 { // folder, game
		if _, err = cstr(); err != nil {
			return info, err
		}
	}
	if b[0] == 'I' {
		var id uint16
		if err := binary.Read(r, binary.LittleEndian, &id); err != nil {
			return info, errors.New("truncated")
		}
	}
	p, err1 := r.ReadByte()
	m, err2 := r.ReadByte()
	if err1 != nil || err2 != nil {
		return info, errors.New("truncated player counts")
	}
	info.Players, info.MaxPlayers = int(p), int(m)
	return info, nil
}

// checkSteamAPI asks the Steam Web API whether the server is listed.
func checkSteamAPI(ctx context.Context, s *Spec, env *Env) Result {
	host := strings.Trim(s.Hostname, "[]")
	if net.ParseIP(host) == nil {
		ips, err := env.resolver().LookupIPAddr(ctx, host)
		if err != nil || len(ips) == 0 {
			return fail("cannot resolve %s", host)
		}
		host = ips[0].IP.String()
	}
	port := s.Port
	if port == 0 {
		port = 27015
	}
	q := url.Values{}
	q.Set("filter", `addr\`+net.JoinHostPort(host, strconv.Itoa(port)))
	q.Set("key", s.SteamAPIKey)
	u := strings.TrimRight(steamAPIBase, "/") + "/IGameServersService/GetServerList/v1/?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return fail("bad Steam API address")
	}
	// No proxy from the environment and no redirects: the URL carries the
	// API key.
	client := &http.Client{Transport: &http.Transport{
		DialContext:       env.dial,
		TLSClientConfig:   steamTLS(env),
		ForceAttemptHTTP2: true,
	}, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("the Steam API redirected") }}
	defer client.CloseIdleConnections()
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		// url.Error carries the URL with the key: report only the cause.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fail("Steam API: %s", netErrText(err))
	}
	defer resp.Body.Close()
	latency := time.Since(start)
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusUnauthorized {
			return fail("Steam API: HTTP %d, check the API key", resp.StatusCode)
		}
		return fail("Steam API: HTTP %d", resp.StatusCode)
	}
	var body struct {
		Response struct {
			Servers []struct {
				Addr       string `json:"addr"`
				Name       string `json:"name"`
				Map        string `json:"map"`
				Players    int    `json:"players"`
				MaxPlayers int    `json:"max_players"`
			} `json:"servers"`
		} `json:"response"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
		return fail("Steam API: bad answer: %v", err)
	}
	if len(body.Response.Servers) == 0 {
		return fail("server is not listed by Steam")
	}
	sv := body.Response.Servers[0]
	r := ok("%s", steamInfo{Name: sv.Name, Map: sv.Map, Players: sv.Players, MaxPlayers: sv.MaxPlayers})
	r.Latency = latency
	return r
}

// steamTLS is the HTTPS configuration for the API: the system roots, or
// env's test roots.
func steamTLS(env *Env) *tls.Config {
	c := &tls.Config{MinVersion: tls.VersionTLS12}
	if env != nil && env.Roots != nil {
		c.RootCAs = env.Roots
	}
	return c
}
