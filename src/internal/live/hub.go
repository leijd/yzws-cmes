package live

import (
	"sync"
	"time"
)

/* Hub 直播实时中转（单进程内存）：
 * - 主播（手机）周期推送 JPEG 画面帧，本 Hub 保留最新帧并广播给所有观看者；
 * - 观看者通过 MJPEG 流或 SSE 事件订阅，Hub 统计在线观众（按用户去重）；
 * - 视频分片/照片落盘后仅广播一条就绪事件，观看端按序号拉取文件播放。
 * 多实例部署时需要把 Hub 换成共享总线；当前服务为单二进制单进程，内存中转即可。 */

type Event struct {
	Type       string // frame|segment|photo|viewers|ended
	Seq        int64  // 帧序号或分片序号
	Kind       string // video|image（segment/photo 事件）
	Frame      []byte // 仅 frame 事件携带最新帧副本
	Viewers    int
	At         int64 // 微秒时间戳
	HostOnline bool
}

type viewerInfo struct {
	userID   string
	employee string
	name     string
}

type sessionState struct {
	latestFrame   []byte
	frameSeq      int64
	frameAt       int64
	lastPublishAt int64
	rtmpOnline    bool // SRS 正在接收 RTMP 推流（on_publish/on_unpublish 钩子维护）
	subs          map[string]chan Event
	viewers       map[string]viewerInfo // connID -> 观众
	ended         bool
}

type Hub struct {
	mu       sync.Mutex
	sessions map[string]*sessionState // key: tenant|session
}

func NewHub() *Hub { return &Hub{sessions: map[string]*sessionState{}} }

func hubKey(tenantID, sessionID string) string { return tenantID + "|" + sessionID }

func (h *Hub) state(tenantID, sessionID string) *sessionState {
	k := hubKey(tenantID, sessionID)
	st, ok := h.sessions[k]
	if !ok {
		st = &sessionState{subs: map[string]chan Event{}, viewers: map[string]viewerInfo{}}
		h.sessions[k] = st
	}
	return st
}

// PublishFrame 发布一帧画面并广播给全部订阅者（慢消费者丢弃最旧帧，不阻塞主播）。
func (h *Hub) PublishFrame(tenantID, sessionID string, frame []byte) int64 {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.state(tenantID, sessionID)
	cp := make([]byte, len(frame))
	copy(cp, frame)
	st.latestFrame = cp
	st.frameSeq++
	st.frameAt = time.Now().UnixMicro()
	st.lastPublishAt = st.frameAt
	ev := Event{Type: "frame", Seq: st.frameSeq, Frame: cp, At: st.frameAt, HostOnline: true}
	h.broadcastLocked(st, ev)
	return st.frameSeq
}

// PublishMedia 视频分片/照片落盘后广播就绪事件。
func (h *Hub) PublishMedia(tenantID, sessionID, kind string, seq int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.state(tenantID, sessionID)
	st.lastPublishAt = time.Now().UnixMicro()
	evType := "segment"
	if kind == "image" {
		evType = "photo"
	}
	h.broadcastLocked(st, Event{Type: evType, Seq: seq, Kind: kind, At: st.lastPublishAt, HostOnline: true})
}

func (h *Hub) broadcastLocked(st *sessionState, ev Event) {
	for _, ch := range st.subs {
		select {
		case ch <- ev:
		default:
			// 慢消费者：丢弃其排队中最旧的一条再入队，保证实时性优先
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

// Subscribe 登记一名观众连接并返回事件通道；viewerCount 为去重后的在线观众数。
func (h *Hub) Subscribe(tenantID, sessionID, connID string, v viewerInfo) (<-chan Event, int, func()) {
	ch := make(chan Event, 4)
	h.mu.Lock()
	st := h.state(tenantID, sessionID)
	st.subs[connID] = ch
	st.viewers[connID] = v
	count := distinctViewersLocked(st)
	h.broadcastLocked(st, Event{Type: "viewers", Viewers: count, At: time.Now().UnixMicro()})
	h.mu.Unlock()

	unsub := func() {
		h.mu.Lock()
		if cur, ok := h.sessions[hubKey(tenantID, sessionID)]; ok {
			delete(cur.subs, connID)
			delete(cur.viewers, connID)
			c := distinctViewersLocked(cur)
			h.broadcastLocked(cur, Event{Type: "viewers", Viewers: c, At: time.Now().UnixMicro()})
		}
		h.mu.Unlock()
	}
	return ch, count, unsub
}

func distinctViewersLocked(st *sessionState) int {
	seen := map[string]bool{}
	for _, v := range st.viewers {
		key := v.userID
		if key == "" {
			key = v.employee
		}
		if key == "" {
			key = v.name
		}
		seen[key] = true
	}
	return len(seen)
}

// SetRTMPOnline 由 SRS on_publish/on_unpublish 钩子维护 RTMP 推流在线状态并广播。
func (h *Hub) SetRTMPOnline(tenantID, sessionID string, online bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.state(tenantID, sessionID)
	if st.rtmpOnline == online {
		return
	}
	st.rtmpOnline = online
	if online {
		st.lastPublishAt = time.Now().UnixMicro()
	}
	h.broadcastLocked(st, Event{Type: "publisher", HostOnline: online, Viewers: distinctViewersLocked(st), At: time.Now().UnixMicro()})
}

// Snapshot 当前会话的实时状态：最新帧、在线观众、主播是否在推流（帧/分片 15 秒内到达，或 SRS RTMP 正在推流）。
func (h *Hub) Snapshot(tenantID, sessionID string) (frame []byte, frameSeq, frameAt int64, viewers int, hostOnline bool, ended bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st, ok := h.sessions[hubKey(tenantID, sessionID)]
	if !ok {
		return nil, 0, 0, 0, false, false
	}
	hostOnline = st.rtmpOnline || (st.lastPublishAt > 0 && time.Now().UnixMicro()-st.lastPublishAt < 15*int64(time.Second/time.Microsecond))
	return st.latestFrame, st.frameSeq, st.frameAt, distinctViewersLocked(st), hostOnline, st.ended
}

// Forget 删除会话的内存状态（场次被删除时调用）：先广播结束事件让观看连接自行收尾，再移除条目。
func (h *Hub) Forget(tenantID, sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := hubKey(tenantID, sessionID)
	st, ok := h.sessions[k]
	if !ok {
		return
	}
	st.ended = true
	st.rtmpOnline = false
	h.broadcastLocked(st, Event{Type: "ended", Viewers: distinctViewersLocked(st), At: time.Now().UnixMicro()})
	delete(h.sessions, k)
}

// MarkEnded 标记会话结束并通知全部观看者；保留最新帧供结束画面展示。
func (h *Hub) MarkEnded(tenantID, sessionID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := h.state(tenantID, sessionID)
	st.ended = true
	h.broadcastLocked(st, Event{Type: "ended", Viewers: distinctViewersLocked(st), At: time.Now().UnixMicro()})
}
