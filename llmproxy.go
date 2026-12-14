package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"

	"golang.org/x/image/webp"
)

// A WebP image as it is in a chat request: a data address in a JSON string.
var webpData = regexp.MustCompile(`data:image/webp;base64,([A-Za-z0-9+/=]+)`)

// webpToPNG gives the request body with each WebP image in it as PNG. An
// image that cannot be read stays as it is.
func webpToPNG(body []byte) []byte {
	return webpData.ReplaceAllFunc(body, func(match []byte) []byte {
		raw, err := base64.StdEncoding.DecodeString(string(webpData.FindSubmatch(match)[1]))
		if err != nil {
			return match
		}
		img, err := webp.Decode(bytes.NewReader(raw))
		if err != nil {
			log.Printf("model proxy: WebP image not converted: %v", err)
			return match
		}
		var out bytes.Buffer
		if err := png.Encode(&out, img); err != nil {
			return match
		}
		return []byte("data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()))
	})
}

// serveModelProxy listens on addr and passes requests on to the model server
// at target, with WebP images made PNG: DeepSeek Harness sends an image that
// has transparency as WebP, which LM Studio refuses.
func serveModelProxy(addr, target string) (net.Listener, error) {
	to, err := url.Parse(target)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	proxy := httputil.NewSingleHostReverseProxy(to)
	proxy.FlushInterval = -1 // replies are streamed
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.Body != nil {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			body = webpToPNG(body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			r.ContentLength = int64(len(body))
			r.Header.Set("Content-Length", strconv.Itoa(len(body)))
		}
		r.Host = to.Host
		proxy.ServeHTTP(w, r)
	})
	go http.Serve(listener, localOnly(handler))
	return listener, nil
}
