package proxy

import (
	"bytes"
	"encoding/base64"
	"errors"
	"mime"
	"mime/multipart"
	"net/textproto"
	"strings"
)

const MaxAttachments = 10
const MaxAttachmentBytes = 1024 * 1024
const MaxTotalAttachmentBytes = 5 * 1024 * 1024

type OutgoingAttachment struct {
	Filename    string `json:"filename"`
	ContentType string `json:"content_type,omitempty"`
	Data        string `json:"data_base64"`
}

func decodeAttachments(in []OutgoingAttachment) ([][]byte, error) {
	if len(in) > MaxAttachments {
		return nil, errors.New("maximum 10 attachments")
	}
	out := [][]byte{}
	total := 0
	for _, a := range in {
		if a.Filename == "" || len(a.Filename) > 255 || strings.ContainsAny(a.Filename, "\r\n/\\") {
			return nil, errors.New("attachment needs a simple filename of 1-255 bytes, without newlines or path separators")
		}
		if len(a.Data) > base64.StdEncoding.EncodedLen(MaxAttachmentBytes) {
			return nil, errors.New("attachment exceeds 1 MiB")
		}
		b, e := base64.StdEncoding.Strict().DecodeString(a.Data)
		if e != nil {
			return nil, errors.New("attachment data_base64 must be standard base64")
		}
		if len(b) > MaxAttachmentBytes {
			return nil, errors.New("attachment exceeds 1 MiB")
		}
		total += len(b)
		if total > MaxTotalAttachmentBytes {
			return nil, errors.New("attachments exceed 5 MiB total")
		}
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		typ, params, e := mime.ParseMediaType(ct)
		if e != nil || strings.ContainsAny(ct, "\r\n") || strings.HasPrefix(typ, "multipart/") || len(params) > 0 {
			return nil, errors.New("attachment content_type must be a simple MIME type without parameters")
		}
		out = append(out, b)
	}
	return out, nil
}
func attachmentSummaries(in []OutgoingAttachment) []Attachment {
	out := []Attachment{}
	for i, a := range in {
		b, _ := base64.StdEncoding.DecodeString(a.Data)
		out = append(out, Attachment{Index: i, Filename: a.Filename, ContentType: a.ContentType, Size: len(b)})
	}
	return out
}
func writeBase64(b *bytes.Buffer, data []byte) {
	s := base64.StdEncoding.EncodeToString(data)
	for len(s) > 76 {
		b.WriteString(s[:76] + "\r\n")
		s = s[76:]
	}
	b.WriteString(s + "\r\n")
}
func attachMIME(raw []byte, attachments []OutgoingAttachment) ([]byte, error) {
	data, e := decodeAttachments(attachments)
	if e != nil {
		return nil, e
	}
	if len(attachments) == 0 {
		return raw, nil
	}
	header, body, _ := bytes.Cut(raw, []byte("\r\n\r\n"))
	var parts bytes.Buffer
	mw := multipart.NewWriter(&parts)
	p, e := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"base64"}})
	if e != nil {
		return nil, e
	}
	p.Write(body)
	for i, a := range attachments {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		p, e = mw.CreatePart(textproto.MIMEHeader{"Content-Type": {mime.FormatMediaType(ct, map[string]string{"name": a.Filename})}, "Content-Disposition": {mime.FormatMediaType("attachment", map[string]string{"filename": a.Filename})}, "Content-Transfer-Encoding": {"base64"}})
		if e != nil {
			return nil, e
		}
		var encoded bytes.Buffer
		writeBase64(&encoded, data[i])
		p.Write(encoded.Bytes())
	}
	if e = mw.Close(); e != nil {
		return nil, e
	}
	header = bytes.Replace(header, []byte("Content-Type: text/plain; charset=utf-8"), []byte("Content-Type: multipart/mixed; boundary="+mw.Boundary()), 1)
	header = bytes.Replace(header, []byte("\r\nContent-Transfer-Encoding: base64"), nil, 1)
	return append(append(header, []byte("\r\n\r\n")...), parts.Bytes()...), nil
}
