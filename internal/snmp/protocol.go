// Package snmp reads devices over SNMP versions 1, 2c and 3: single values
// for Status monitors (internal/probe), and the usual tables of switches,
// UPSs, printers and hosts as metrics for Observe (docs/OBSERVABILITY.md),
// read by Core or by an agent.
package snmp

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"net"
	"strconv"
	"time"
	"unicode"
	"unicode/utf8"

	ber "github.com/go-asn1-ber/asn1-ber"
)

// SNMP PDU tags (context class, constructed).
const (
	snmpGetRequest  = 0
	snmpGetResponse = 2
	snmpReport      = 8
)

// SNMPv3 message flags.
const (
	snmpFlagAuth       = 1
	snmpFlagPriv       = 2
	snmpFlagReportable = 4
)

// snmpResend is how long to wait for an answer before sending again.
var snmpResend = 3 * time.Second

func snmpErrorName(code int64) string {
	names := []string{"noError", "tooBig", "noSuchName", "badValue", "readOnly", "genErr", "noAccess",
		"wrongType", "wrongLength", "wrongEncoding", "wrongValue", "noCreation", "inconsistentValue",
		"resourceUnavailable", "commitFailed", "undoFailed", "authorizationError", "notWritable", "inconsistentName"}
	if code >= 0 && int(code) < len(names) {
		return names[code]
	}
	return strconv.FormatInt(code, 10)
}

// snmpVarbind is one variable binding; a nil Value encodes as NULL.
type snmpVarbind struct {
	OID   string
	Value *ber.Packet
}

// snmpPDUData is a decoded PDU.
type snmpPDUData struct {
	Tag                        ber.Tag
	ReqID, ErrStatus, ErrIndex int64
	Varbinds                   []snmpVarbind
}

func snmpInt(v int64) *ber.Packet {
	return ber.NewInteger(ber.ClassUniversal, ber.TypePrimitive, ber.TagInteger, v, "")
}

func snmpOctets(b []byte) *ber.Packet {
	return ber.NewString(ber.ClassUniversal, ber.TypePrimitive, ber.TagOctetString, string(b), "")
}

// snmpPDU encodes a PDU.
func snmpPDU(tag ber.Tag, reqID, errStatus, errIndex int64, vbs []snmpVarbind) *ber.Packet {
	p := ber.Encode(ber.ClassContext, ber.TypeConstructed, tag, nil, "")
	p.AppendChild(snmpInt(reqID))
	p.AppendChild(snmpInt(errStatus))
	p.AppendChild(snmpInt(errIndex))
	list := ber.NewSequence("")
	for _, vb := range vbs {
		seq := ber.NewSequence("")
		seq.AppendChild(ber.NewOID(ber.ClassUniversal, ber.TypePrimitive, ber.TagObjectIdentifier, vb.OID, ""))
		v := vb.Value
		if v == nil {
			v = ber.Encode(ber.ClassUniversal, ber.TypePrimitive, ber.TagNULL, nil, "")
		}
		seq.AppendChild(v)
		list.AppendChild(seq)
	}
	p.AppendChild(list)
	return p
}

// snmpParsePDU decodes a PDU.
func snmpParsePDU(p *ber.Packet) (*snmpPDUData, error) {
	if p == nil || p.ClassType != ber.ClassContext || p.TagType != ber.TypeConstructed || len(p.Children) < 4 {
		return nil, errors.New("not an SNMP PDU")
	}
	d := &snmpPDUData{Tag: p.Tag}
	for i, dst := range []*int64{&d.ReqID, &d.ErrStatus, &d.ErrIndex} {
		v, ok := p.Children[i].Value.(int64)
		if !ok {
			return nil, errors.New("bad SNMP PDU header")
		}
		*dst = v
	}
	for _, vb := range p.Children[3].Children {
		if len(vb.Children) != 2 {
			return nil, errors.New("bad SNMP variable binding")
		}
		oid, _ := vb.Children[0].Value.(string)
		d.Varbinds = append(d.Varbinds, snmpVarbind{OID: oid, Value: vb.Children[1]})
	}
	return d, nil
}

// snmpValue formats a variable binding's value.
func snmpValue(p *ber.Packet) (string, error) {
	switch p.ClassType {
	case ber.ClassUniversal:
		switch p.Tag {
		case ber.TagInteger:
			v, _ := p.Value.(int64)
			return strconv.FormatInt(v, 10), nil
		case ber.TagOctetString:
			return snmpOctetText(p.ByteValue), nil
		case ber.TagObjectIdentifier:
			v, _ := p.Value.(string)
			return v, nil
		case ber.TagNULL:
			return "", nil
		}
	case ber.ClassApplication:
		data := p.Data.Bytes()
		switch p.Tag {
		case 0: // IpAddress
			if len(data) == 4 {
				return net.IP(data).String(), nil
			}
		case 1, 2, 3, 6: // Counter32, Gauge32, TimeTicks, Counter64
			if len(data) > 9 {
				return "", errors.New("SNMP number too large")
			}
			var v uint64
			for _, b := range data {
				v = v<<8 | uint64(b)
			}
			return strconv.FormatUint(v, 10), nil
		case 4: // Opaque
			return "0x" + hex.EncodeToString(data), nil
		}
	case ber.ClassContext:
		switch p.Tag {
		case 0:
			return "", errors.New("no such object at this OID")
		case 1:
			return "", errors.New("no such instance at this OID")
		case 2:
			return "", errors.New("end of MIB view")
		}
	}
	return "", fmt.Errorf("unsupported SNMP value type %d/%d", p.ClassType, p.Tag)
}

// snmpOctetText shows an octet string as text when it is printable, else
// as hex.
func snmpOctetText(b []byte) string {
	t := bytes.TrimRight(b, "\x00")
	if utf8.Valid(t) && !bytes.ContainsFunc(t, func(r rune) bool { return unicode.IsControl(r) && r != '\t' && r != '\n' && r != '\r' }) {
		return string(t)
	}
	return "0x" + hex.EncodeToString(b)
}

// snmpExchange sends req, resending while nothing answers, until accept
// takes an answer.
func snmpExchange(ctx context.Context, conn net.Conn, req []byte, accept func([]byte) bool) error {
	buf := make([]byte, 65535)
	var lastErr error
	for try := 0; try < 3 && ctx.Err() == nil; try++ {
		if _, err := conn.Write(req); err != nil {
			return err
		}
		wait := time.Now().Add(snmpResend)
		if d, ok := ctx.Deadline(); ok && d.Before(wait) {
			wait = d
		}
		conn.SetReadDeadline(wait)
		for {
			n, err := conn.Read(buf)
			if err != nil {
				lastErr = err
				break
			}
			if accept(bytes.Clone(buf[:n])) {
				return nil
			}
		}
		var ne net.Error
		if !errors.As(lastErr, &ne) || !ne.Timeout() {
			return lastErr
		}
	}
	return errors.New("no answer from SNMP agent")
}

func snmpRandID() int64 {
	var b [4]byte
	rand.Read(b[:])
	return int64(binary.BigEndian.Uint32(b[:]) & 0x7fffffff)
}

// snmpCommunityMsg encodes an SNMPv1 (version 0) or v2c (1) message.
func snmpCommunityMsg(version int64, community string, pdu *ber.Packet) []byte {
	m := ber.NewSequence("")
	m.AppendChild(snmpInt(version))
	m.AppendChild(snmpOctets([]byte(community)))
	m.AppendChild(pdu)
	return m.Bytes()
}

// snmpParseCommunity decodes an SNMPv1/v2c message.
func snmpParseCommunity(b []byte) (int64, string, *snmpPDUData, error) {
	p, err := ber.DecodePacketErr(b)
	if err != nil {
		return 0, "", nil, err
	}
	if len(p.Children) != 3 {
		return 0, "", nil, errors.New("not an SNMP message")
	}
	version, _ := p.Children[0].Value.(int64)
	pdu, err := snmpParsePDU(p.Children[2])
	if err != nil {
		return 0, "", nil, err
	}
	return version, string(p.Children[1].ByteValue), pdu, nil
}

// SNMPv3 (RFC 3412, USM RFC 3414, AES RFC 3826, SHA-2 RFC 7860).

// snmpUser is a USM user with keys localised to one engine.
type snmpUser struct {
	Name             string
	Auth, Priv       string // md5, sha, sha256; des, aes
	AuthKey, PrivKey []byte
}

// snmpUSM is the USM security parameters of a message.
type snmpUSM struct {
	EngineID               []byte
	Boots, Time            int64
	User                   string
	AuthParams, PrivParams []byte
}

// snmpV3Msg is an SNMPv3 message.
type snmpV3Msg struct {
	MsgID           int64
	Flags           byte
	USM             snmpUSM
	ContextEngineID []byte
	ContextName     string
}

func snmpHash(proto string) func() hash.Hash {
	switch proto {
	case "sha":
		return sha1.New
	case "sha256":
		return sha256.New
	}
	return md5.New
}

func snmpAuthLen(proto string) int {
	if proto == "sha256" {
		return 24
	}
	return 12
}

// snmpPasswordToKey turns a password into a key (RFC 3414 A.2).
func snmpPasswordToKey(proto, password string) []byte {
	h := snmpHash(proto)()
	pw := []byte(password)
	if len(pw) == 0 {
		return h.Sum(nil)
	}
	buf := make([]byte, 64)
	idx := 0
	for count := 0; count < 1048576; count += 64 {
		for i := range buf {
			buf[i] = pw[idx%len(pw)]
			idx++
		}
		h.Write(buf)
	}
	return h.Sum(nil)
}

// snmpLocalizeKey localises a key to an engine (RFC 3414 2.6).
func snmpLocalizeKey(proto string, key, engineID []byte) []byte {
	h := snmpHash(proto)()
	h.Write(key)
	h.Write(engineID)
	h.Write(key)
	return h.Sum(nil)
}

// snmpNewUser derives a user's keys for an engine.
func snmpNewUser(c Config, engineID []byte) *snmpUser {
	u := &snmpUser{Name: c.Username}
	if c.AuthKey == "" {
		return u
	}
	u.Auth = c.AuthProtocol
	if u.Auth == "" {
		u.Auth = "md5"
	}
	u.AuthKey = snmpLocalizeKey(u.Auth, snmpPasswordToKey(u.Auth, c.AuthKey), engineID)
	if c.PrivKey != "" {
		u.Priv = c.PrivProtocol
		if u.Priv == "" || u.Priv == "aes128" {
			u.Priv = "aes"
		}
		u.PrivKey = snmpLocalizeKey(u.Auth, snmpPasswordToKey(u.Auth, c.PrivKey), engineID)
	}
	return u
}

func snmpMAC(u *snmpUser, msg []byte) []byte {
	m := hmac.New(snmpHash(u.Auth), u.AuthKey)
	m.Write(msg)
	return m.Sum(nil)[:snmpAuthLen(u.Auth)]
}

// snmpEncrypt encrypts a scoped PDU and returns it with the privacy
// parameters (the salt).
func snmpEncrypt(u *snmpUser, boots, engineTime int64, plain []byte) ([]byte, []byte, error) {
	salt := make([]byte, 8)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	if u.Priv == "des" {
		binary.BigEndian.PutUint32(salt, uint32(boots))
		block, err := des.NewCipher(u.PrivKey[:8])
		if err != nil {
			return nil, nil, err
		}
		iv := make([]byte, 8)
		for i := range iv {
			iv[i] = u.PrivKey[8+i] ^ salt[i]
		}
		if r := len(plain) % 8; r != 0 {
			plain = append(bytes.Clone(plain), make([]byte, 8-r)...)
		}
		out := make([]byte, len(plain))
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(out, plain)
		return out, salt, nil
	}
	out, err := snmpAESCFB(u, boots, engineTime, salt, plain, true)
	return out, salt, err
}

// snmpDecrypt reverses snmpEncrypt.
func snmpDecrypt(u *snmpUser, boots, engineTime int64, salt, data []byte) ([]byte, error) {
	if len(salt) != 8 {
		return nil, errors.New("bad SNMPv3 privacy parameters")
	}
	if u.Priv == "des" {
		if len(data)%8 != 0 {
			return nil, errors.New("bad SNMPv3 DES ciphertext length")
		}
		block, err := des.NewCipher(u.PrivKey[:8])
		if err != nil {
			return nil, err
		}
		iv := make([]byte, 8)
		for i := range iv {
			iv[i] = u.PrivKey[8+i] ^ salt[i]
		}
		out := make([]byte, len(data))
		cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
		return out, nil
	}
	return snmpAESCFB(u, boots, engineTime, salt, data, false)
}

// snmpAESCFB is AES-128 in 128-bit CFB mode with the RFC 3826 IV.
func snmpAESCFB(u *snmpUser, boots, engineTime int64, salt, in []byte, encrypt bool) ([]byte, error) {
	block, err := aes.NewCipher(u.PrivKey[:16])
	if err != nil {
		return nil, err
	}
	iv := make([]byte, 16)
	binary.BigEndian.PutUint32(iv, uint32(boots))
	binary.BigEndian.PutUint32(iv[4:], uint32(engineTime))
	copy(iv[8:], salt)
	out := make([]byte, len(in))
	ks := make([]byte, 16)
	for i := 0; i < len(in); i += 16 {
		block.Encrypt(ks, iv)
		end := min(i+16, len(in))
		for j := i; j < end; j++ {
			out[j] = in[j] ^ ks[j-i]
		}
		if encrypt {
			copy(iv, out[i:end])
		} else {
			copy(iv, in[i:end])
		}
	}
	return out, nil
}

// snmpV3Encode encodes, encrypts and authenticates a message as its flags
// say.
func snmpV3Encode(m *snmpV3Msg, u *snmpUser, pdu *ber.Packet) ([]byte, error) {
	scoped := ber.NewSequence("")
	scoped.AppendChild(snmpOctets(m.ContextEngineID))
	scoped.AppendChild(snmpOctets([]byte(m.ContextName)))
	scoped.AppendChild(pdu)
	msgData := scoped
	var privParams []byte
	if m.Flags&snmpFlagPriv != 0 {
		enc, salt, err := snmpEncrypt(u, m.USM.Boots, m.USM.Time, scoped.Bytes())
		if err != nil {
			return nil, err
		}
		msgData, privParams = snmpOctets(enc), salt
	}
	authLen := 0
	if m.Flags&snmpFlagAuth != 0 {
		authLen = snmpAuthLen(u.Auth)
	}
	build := func(fill byte) []byte {
		usm := ber.NewSequence("")
		usm.AppendChild(snmpOctets(m.USM.EngineID))
		usm.AppendChild(snmpInt(m.USM.Boots))
		usm.AppendChild(snmpInt(m.USM.Time))
		usm.AppendChild(snmpOctets([]byte(m.USM.User)))
		usm.AppendChild(snmpOctets(bytes.Repeat([]byte{fill}, authLen)))
		usm.AppendChild(snmpOctets(privParams))
		hdr := ber.NewSequence("")
		hdr.AppendChild(snmpInt(m.MsgID))
		hdr.AppendChild(snmpInt(65507))
		hdr.AppendChild(snmpOctets([]byte{m.Flags}))
		hdr.AppendChild(snmpInt(3)) // USM
		msg := ber.NewSequence("")
		msg.AppendChild(snmpInt(3))
		msg.AppendChild(hdr)
		msg.AppendChild(snmpOctets(usm.Bytes()))
		msg.AppendChild(msgData)
		return msg.Bytes()
	}
	out := build(0)
	if authLen > 0 {
		// The authentication parameters are where a build with other
		// placeholder bytes differs.
		other := build(0xff)
		at := 0
		for at < len(out) && out[at] == other[at] {
			at++
		}
		copy(out[at:at+authLen], snmpMAC(u, out))
	}
	return out, nil
}

// snmpV3Decode decodes a message, checking its authentication and
// decrypting it with the user userFor returns for its USM parameters.
func snmpV3Decode(b []byte, userFor func(*snmpUSM) *snmpUser) (*snmpV3Msg, *snmpPDUData, error) {
	p, err := ber.DecodePacketErr(b)
	if err != nil {
		return nil, nil, err
	}
	if len(p.Children) != 4 || len(p.Children[1].Children) != 4 {
		return nil, nil, errors.New("not an SNMPv3 message")
	}
	if v, _ := p.Children[0].Value.(int64); v != 3 {
		return nil, nil, errors.New("not an SNMPv3 message")
	}
	hdr := p.Children[1].Children
	m := &snmpV3Msg{}
	m.MsgID, _ = hdr[0].Value.(int64)
	if len(hdr[2].ByteValue) != 1 {
		return nil, nil, errors.New("bad SNMPv3 flags")
	}
	m.Flags = hdr[2].ByteValue[0]
	usmP, err := ber.DecodePacketErr(p.Children[2].ByteValue)
	if err != nil || len(usmP.Children) != 6 {
		return nil, nil, errors.New("bad SNMPv3 security parameters")
	}
	uc := usmP.Children
	m.USM = snmpUSM{EngineID: uc[0].ByteValue, User: string(uc[3].ByteValue), AuthParams: uc[4].ByteValue, PrivParams: uc[5].ByteValue}
	m.USM.Boots, _ = uc[1].Value.(int64)
	m.USM.Time, _ = uc[2].Value.(int64)

	var u *snmpUser
	if m.Flags&(snmpFlagAuth|snmpFlagPriv) != 0 {
		if u = userFor(&m.USM); u == nil || u.Auth == "" {
			return m, nil, errors.New("authenticated SNMPv3 message for an unknown user")
		}
	}
	if m.Flags&snmpFlagAuth != 0 {
		ap := m.USM.AuthParams
		at := bytes.Index(b, ap)
		if len(ap) != snmpAuthLen(u.Auth) || at < 0 {
			return m, nil, errors.New("bad SNMPv3 authentication parameters")
		}
		c := bytes.Clone(b)
		clear(c[at : at+len(ap)])
		if !hmac.Equal(snmpMAC(u, c), ap) {
			return m, nil, errors.New("SNMPv3 message failed authentication: check the auth key")
		}
	}
	scoped := p.Children[3]
	if m.Flags&snmpFlagPriv != 0 {
		if u.Priv == "" {
			return m, nil, errors.New("encrypted SNMPv3 message, but no privacy key is set")
		}
		plain, err := snmpDecrypt(u, m.USM.Boots, m.USM.Time, m.USM.PrivParams, scoped.ByteValue)
		if err != nil {
			return m, nil, err
		}
		if scoped, err = ber.DecodePacketErr(plain); err != nil {
			return m, nil, errors.New("SNMPv3 message did not decrypt: check the privacy key")
		}
	}
	if len(scoped.Children) != 3 {
		return m, nil, errors.New("bad SNMPv3 scoped PDU")
	}
	m.ContextEngineID = scoped.Children[0].ByteValue
	m.ContextName = string(scoped.Children[1].ByteValue)
	pdu, err := snmpParsePDU(scoped.Children[2])
	return m, pdu, err
}

// snmpReportReasons names the usmStats counters a Report carries.
var snmpReportReasons = map[string]string{
	"1.3.6.1.6.3.15.1.1.1.0": "unsupported security level",
	"1.3.6.1.6.3.15.1.1.2.0": "not in time window",
	"1.3.6.1.6.3.15.1.1.3.0": "unknown user name",
	"1.3.6.1.6.3.15.1.1.4.0": "unknown engine ID",
	"1.3.6.1.6.3.15.1.1.5.0": "wrong digest (check the auth key and protocol)",
	"1.3.6.1.6.3.15.1.1.6.0": "decryption error (check the privacy key and protocol)",
}

func snmpReportText(pdu *snmpPDUData) string {
	if len(pdu.Varbinds) > 0 {
		if r, ok := snmpReportReasons[pdu.Varbinds[0].OID]; ok {
			return "SNMPv3 agent reported " + r
		}
		return "SNMPv3 agent reported " + pdu.Varbinds[0].OID
	}
	return "SNMPv3 agent sent an empty report"
}
