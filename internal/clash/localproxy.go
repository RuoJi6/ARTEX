package clash

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// LocalProxy 是某个订阅节点在进程内起的本地 HTTP 代理。
//
// 它只监听 127.0.0.1 的随机端口，外部无法访问；对外表现为一个普通的
// HTTP 代理地址（http://127.0.0.1:port），因此可以原样交给现有代理池，
// 复用它的健康检查、失败轮换、定时轮换与按任务路由。
type LocalProxy struct {
	node   *Node
	dialer Dialer
	ln     net.Listener
	server *http.Server

	closeOnce sync.Once
}

// idleTimeout 是一条代理连接在没有任何数据流动后允许存活的时间。
// 订阅节点常被用于爬虫/扫描，连接容易半开，超时回收避免泄漏。
const idleTimeout = 5 * time.Minute

// StartLocalProxy 为节点启动本地 HTTP 代理监听。
func StartLocalProxy(n *Node) (*LocalProxy, error) {
	dialer, err := NewDialer(n)
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("监听本地端口失败: %w", err)
	}
	p := &LocalProxy{node: n, dialer: dialer, ln: ln}
	p.server = &http.Server{
		Handler: http.HandlerFunc(p.serveHTTP),
		// 不设 ReadTimeout/WriteTimeout：CONNECT 之后的隧道是长连接，
		// 由 copy 双向各自带空闲超时来兜底。
		IdleTimeout: idleTimeout,
	}
	go func() { _ = p.server.Serve(ln) }()
	return p, nil
}

// Addr 返回本地代理地址（http://127.0.0.1:port），可直接作为上游代理 URL。
func (p *LocalProxy) Addr() string {
	if p == nil || p.ln == nil {
		return ""
	}
	return "http://" + p.ln.Addr().String()
}

// Node 返回该监听对应的订阅节点。
func (p *LocalProxy) Node() *Node { return p.node }

// Close 停止监听、断开所有连接，并释放出站持有的资源。
func (p *LocalProxy) Close() error {
	if p == nil {
		return nil
	}
	var err error
	p.closeOnce.Do(func() {
		err = p.server.Close()
		// 出站内部可能持有连接池 / QUIC 会话，必须一并释放，否则订阅刷新
		// 时被替换掉的节点会持续泄漏。
		if closer, ok := p.dialer.(interface{ Close() error }); ok {
			if cerr := closer.Close(); cerr != nil && err == nil {
				err = cerr
			}
		}
	})
	return err
}

func (p *LocalProxy) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.handleConnect(w, r)
		return
	}
	p.handleForward(w, r)
}

// handleConnect 处理 HTTPS 隧道：拨到目标后回 200，然后把两端字节对拷。
func (p *LocalProxy) handleConnect(w http.ResponseWriter, r *http.Request) {
	target := r.Host
	if target == "" {
		writeProxyError(w, http.StatusBadRequest, "缺少目标地址")
		return
	}
	if _, _, err := net.SplitHostPort(target); err != nil {
		// 允许省略端口的 CONNECT（默认 443）。
		target = net.JoinHostPort(target, "443")
	}
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout)
	defer cancel()
	upstream, err := p.dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer upstream.Close()

	hj, ok := w.(http.Hijacker)
	if !ok {
		writeProxyError(w, http.StatusInternalServerError, "连接不支持劫持")
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		writeProxyError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer client.Close()

	if _, err := client.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n")); err != nil {
		return
	}
	// Hijack 之后 buf 里可能已缓存了客户端提前发来的数据，必须先倒出去。
	if n := buf.Reader.Buffered(); n > 0 {
		pre := make([]byte, n)
		if _, err := io.ReadFull(buf.Reader, pre); err == nil {
			if _, err := upstream.Write(pre); err != nil {
				return
			}
		}
	}
	pipe(client, upstream)
}

// handleForward 处理明文 HTTP 请求（绝对 URI 形式）。
// 代理池的健康探测与 MITM 上游都可能发这类请求。
func (p *LocalProxy) handleForward(w http.ResponseWriter, r *http.Request) {
	if r.URL == nil || r.URL.Host == "" {
		writeProxyError(w, http.StatusBadRequest, "需要绝对 URI 形式的代理请求")
		return
	}
	target := r.URL.Host
	if _, _, err := net.SplitHostPort(target); err != nil {
		if r.URL.Scheme == "https" {
			target = net.JoinHostPort(target, "443")
		} else {
			target = net.JoinHostPort(target, "80")
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), dialTimeout)
	defer cancel()
	upstream, err := p.dialer.DialContext(ctx, "tcp", target)
	if err != nil {
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer upstream.Close()

	// 去掉逐跳头再转发，否则对端可能因为 Connection: keep-alive 语义错乱。
	outReq := r.Clone(r.Context())
	outReq.RequestURI = ""
	stripHopByHop(outReq.Header)
	if outReq.Host == "" {
		outReq.Host = r.URL.Host
	}
	if err := outReq.Write(upstream); err != nil {
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	resp, err := http.ReadResponse(bufio.NewReader(upstream), outReq)
	if err != nil {
		writeProxyError(w, http.StatusBadGateway, err.Error())
		return
	}
	defer resp.Body.Close()
	stripHopByHop(resp.Header)
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// pipe 把 client 与 upstream 两个方向对拷，任一方向结束即收尾。
func pipe(client, upstream net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	half := func(dst, src net.Conn) {
		defer wg.Done()
		_, _ = copyWithIdleTimeout(dst, src)
		// 关闭写半边，让对端感知到 EOF，而不是等超时。
		if cw, ok := dst.(interface{ CloseWrite() error }); ok {
			_ = cw.CloseWrite()
		} else {
			_ = dst.SetReadDeadline(time.Now())
		}
	}
	go half(upstream, client)
	go half(client, upstream)
	wg.Wait()
}

// copyWithIdleTimeout 按块拷贝，每块刷新空闲截止时间。
// 单纯的 io.Copy 会让一条死连接永远挂着。
func copyWithIdleTimeout(dst, src net.Conn) (int64, error) {
	buf := make([]byte, 32*1024)
	var total int64
	for {
		_ = src.SetReadDeadline(time.Now().Add(idleTimeout))
		n, rerr := src.Read(buf)
		if n > 0 {
			_ = dst.SetWriteDeadline(time.Now().Add(idleTimeout))
			written, werr := dst.Write(buf[:n])
			total += int64(written)
			if werr != nil {
				return total, werr
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				return total, nil
			}
			return total, rerr
		}
	}
}

// hopByHopHeaders 是逐跳头，转发时必须剔除。
var hopByHopHeaders = []string{
	"Connection",
	"Proxy-Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

func stripHopByHop(h http.Header) {
	for _, name := range hopByHopHeaders {
		h.Del(name)
	}
}

func writeProxyError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	// 错误里可能带节点地址，截断长度避免把内部细节整段吐给客户端。
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	_, _ = w.Write([]byte(strings.TrimSpace(msg) + "\n"))
}
