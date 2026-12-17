#!/usr/bin/env python3
"""本地联调用的假上游（OpenAI 兼容 + Anthropic /v1/messages，支持流式与 usage）。

用法: python3 scripts/fake_upstream.py [port]
"""
import json
import sys
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1]) if len(sys.argv) > 1 else 19000


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def log_message(self, fmt, *args):  # 静音
        pass

    def _send_json(self, obj, status=200):
        body = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        if self.path.endswith("/models"):
            self._send_json({"object": "list", "data": [
                {"id": "gpt-4o", "object": "model", "owned_by": "openai"},
                {"id": "gpt-4o-mini", "object": "model", "owned_by": "openai"},
                {"id": "o3-mini", "object": "model", "owned_by": "openai"},
            ]})
            return
        self._send_json({"error": {"message": "not found"}}, 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0"))
        try:
            payload = json.loads(self.rfile.read(length) or b"{}")
        except Exception:
            payload = {}
        path = self.path
        if path.endswith("/chat/completions"):
            return self.chat(payload)
        if path.endswith("/responses"):
            return self.handle_responses(payload)
        if path.endswith("/embeddings"):
            return self._send_json({"object": "list", "data": [{"object": "embedding", "index": 0, "embedding": [0.1, 0.2]}],
                                    "usage": {"prompt_tokens": 42, "total_tokens": 42}})
        if path.endswith("/messages"):
            return self.anthropic_messages(payload)
        self._send_json({"error": {"message": "unknown path " + path}}, 404)

    # ---------- chat completions ----------
    def chat(self, payload):
        prompt_tokens, completion_tokens, cached = 123, 45, 64
        usage = {"prompt_tokens": prompt_tokens, "completion_tokens": completion_tokens,
                 "total_tokens": prompt_tokens + completion_tokens,
                 "prompt_tokens_details": {"cached_tokens": cached}}
        if payload.get("stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "close")
            self.end_headers()
            for piece in ["你好", "，我是", "假上游"]:
                chunk = {"id": "chatcmpl-fake", "object": "chat.completion.chunk",
                         "created": int(time.time()), "model": payload.get("model"),
                         "choices": [{"index": 0, "delta": {"content": piece}}]}
                self.wfile.write(("data: " + json.dumps(chunk, ensure_ascii=False) + "\n\n").encode())
                self.wfile.flush()
                time.sleep(0.02)
            last = {"id": "chatcmpl-fake", "object": "chat.completion.chunk",
                    "created": int(time.time()), "model": payload.get("model"),
                    "choices": [], "usage": usage}
            self.wfile.write(("data: " + json.dumps(last, ensure_ascii=False) + "\n\n").encode())
            self.wfile.write(b"data: [DONE]\n\n")
            self.wfile.flush()
            self.close_connection = True
            return
        self._send_json({
            "id": "chatcmpl-fake", "object": "chat.completion", "created": int(time.time()),
            "model": payload.get("model"),
            "choices": [{"index": 0, "message": {"role": "assistant", "content": "你好，我是假上游"},
                         "finish_reason": "stop"}],
            "usage": usage,
        })

    # ---------- anthropic messages ----------
    def anthropic_messages(self, payload):
        """Anthropic Messages API 假上游：input 60 + cache_read 40 = 总输入 100，输出 25。"""
        usage = {"input_tokens": 60, "output_tokens": 25, "cache_read_input_tokens": 40,
                 "cache_creation_input_tokens": 0}
        if payload.get("stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.send_header("Connection", "close")
            self.end_headers()

            def event(name, data):
                self.wfile.write(
                    f"event: {name}\ndata: {json.dumps(data, ensure_ascii=False)}\n\n".encode())
                self.wfile.flush()

            event("message_start", {"type": "message_start", "message": {
                "id": "msg_fake", "type": "message", "role": "assistant",
                "model": payload.get("model"), "content": [], "stop_reason": None,
                "stop_sequence": None,
                "usage": {"input_tokens": 60, "output_tokens": 0, "cache_read_input_tokens": 40}}})
            event("content_block_start", {"type": "content_block_start", "index": 0,
                                          "content_block": {"type": "text", "text": ""}})
            for piece in ["你好", "，我是", "Anthropic 假上游"]:
                event("content_block_delta", {"type": "content_block_delta", "index": 0,
                                              "delta": {"type": "text_delta", "text": piece}})
                time.sleep(0.02)
            event("content_block_stop", {"type": "content_block_stop", "index": 0})
            event("message_delta", {"type": "message_delta",
                                    "delta": {"stop_reason": "end_turn", "stop_sequence": None},
                                    "usage": {"output_tokens": 25}})
            event("message_stop", {"type": "message_stop"})
            self.close_connection = True
            return
        self._send_json({
            "id": "msg_fake", "type": "message", "role": "assistant",
            "model": payload.get("model"),
            "content": [{"type": "text", "text": "你好，我是 Anthropic 假上游"}],
            "stop_reason": "end_turn", "stop_sequence": None,
            "usage": usage,
        })

    # ---------- responses api ----------
    def handle_responses(self, payload):
        usage = {"input_tokens": 80, "output_tokens": 22, "total_tokens": 102,
                 "input_tokens_details": {"cached_tokens": 30},
                 "output_tokens_details": {"reasoning_tokens": 5}}
        if payload.get("stream"):
            self.send_response(200)
            self.send_header("Content-Type", "text/event-stream")
            self.send_header("Cache-Control", "no-cache")
            self.end_headers()

            def event(name, data):
                self.wfile.write(f"event: {name}\ndata: {json.dumps(data, ensure_ascii=False)}\n\n".encode())
                self.wfile.flush()

            event("response.created", {"type": "response.created",
                                       "response": {"id": "resp_fake", "status": "in_progress"}})
            event("response.output_text.delta", {"type": "response.output_text.delta", "delta": "你好"})
            event("response.output_text.delta", {"type": "response.output_text.delta", "delta": "世界"})
            event("response.completed", {"type": "response.completed",
                                         "response": {"id": "resp_fake", "status": "completed",
                                                      "output": [], "usage": usage}})
            self.close_connection = True
            return
        self._send_json({"id": "resp_fake", "object": "response", "status": "completed",
                         "model": payload.get("model"), "output": [
                             {"type": "message", "role": "assistant",
                              "content": [{"type": "output_text", "text": "你好，我是假上游"}]}],
                         "usage": usage})


if __name__ == "__main__":
    print(f"fake upstream listening on http://127.0.0.1:{PORT}/v1", flush=True)
    ThreadingHTTPServer(("127.0.0.1", PORT), Handler).serve_forever()
