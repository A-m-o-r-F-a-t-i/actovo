#!/usr/bin/env sh
set -eu

BASE_URL="${ACTOVO_SMOKE_URL:-http://127.0.0.1:8765}"
TIMEOUT="${ACTOVO_SMOKE_TIMEOUT_SECONDS:-5}"

if ! command -v python3 >/dev/null 2>&1; then
  echo "ACTOVO Docker check failed: python3 is required to validate MCP JSON responses" >&2
  exit 1
fi

export BASE_URL
export TIMEOUT
export ACTOVO_AUTH_TOKEN="${ACTOVO_AUTH_TOKEN:-}"

python3 - <<'PY'
import json
import os
import sys
import time
import urllib.error
import urllib.request

base_url = os.environ["BASE_URL"].rstrip("/")
timeout = float(os.environ["TIMEOUT"])
token = os.environ.get("ACTOVO_AUTH_TOKEN", "")
attempts = int(os.environ.get("ACTOVO_SMOKE_ATTEMPTS", "10"))


def read_mcp_response(response, request_id):
    if response.headers.get_content_type() != "text/event-stream":
        return json.load(response)

    # SSE 可以先发送通知。只取与请求 ID 匹配的完整事件，避免等到流关闭。
    data = []
    for raw_line in response:
        line = raw_line.decode("utf-8").rstrip("\r\n")
        if line.startswith("data:"):
            value = line[5:]
            data.append(value[1:] if value.startswith(" ") else value)
        elif not line and data:
            message = json.loads("\n".join(data))
            if isinstance(message, dict) and message.get("id") == request_id:
                return message
            data.clear()
    raise RuntimeError(f"MCP stream closed before response {request_id}")


def request(method, path, payload=None):
    data = None
    headers = {}
    if payload is not None:
        data = json.dumps(payload).encode("utf-8")
        headers["content-type"] = "application/json"
    # Streamable HTTP 客户端必须同时声明可接收 JSON 和 SSE；即使当前服务返回 JSON，
    # 官方 MCP SDK 也会在协议入口校验这两个媒体类型。
    if path == "/mcp":
        headers["accept"] = "application/json, text/event-stream"
    if token:
        headers["authorization"] = f"Bearer {token}"
    req = urllib.request.Request(base_url + path, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            if payload is not None:
                return resp.status, read_mcp_response(resp, payload["id"])
            body = resp.read().decode("utf-8")
            return resp.status, body
    except urllib.error.HTTPError as exc:
        body = exc.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"{method} {path} returned HTTP {exc.code}: {body.strip()}") from exc
    except urllib.error.URLError as exc:
        raise RuntimeError(f"{method} {path} failed: {exc.reason}") from exc


def mcp(method, params=None, request_id=1):
    payload = {"jsonrpc": "2.0", "id": request_id, "method": method}
    if params is not None:
        payload["params"] = params
    try:
        _, parsed = request("POST", "/mcp", payload)
    except json.JSONDecodeError as exc:
        raise RuntimeError(f"MCP {method} returned malformed JSON: {exc}") from exc
    if not isinstance(parsed, dict) or parsed.get("jsonrpc") != "2.0" or parsed.get("id") != request_id:
        raise RuntimeError(f"MCP {method} returned an invalid response envelope")
    if "error" in parsed:
        raise RuntimeError(f"MCP {method} returned error: {parsed['error']}")
    if "result" not in parsed:
        raise RuntimeError(f"MCP {method} response missing result: {parsed}")
    return parsed["result"]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def tool_call(name, arguments, request_id):
    envelope = mcp("tools/call", {"name": name, "arguments": arguments}, request_id=request_id)
    # MCP 将 isError 定义为可选字段；缺省值表示成功，只有显式 true 才是工具错误。
    require(envelope.get("isError", False) is False, f"{name} returned an error envelope: {envelope}")
    return envelope.get("structuredContent") or {}


try:
    print(f"==> healthz {base_url}/healthz")
    health_body = None
    last_error = None
    for attempt in range(1, attempts + 1):
        try:
            _, health_body = request("GET", "/healthz")
            break
        except Exception as exc:
            last_error = exc
            if attempt == attempts:
                raise
            time.sleep(1)
    if health_body is None:
        raise RuntimeError(f"healthz did not respond: {last_error}")
    health = json.loads(health_body)
    require(health.get("ok") is True, f"healthz did not return ok=true: {health}")
    print("healthz ok")

    print("==> MCP initialize")
    init = mcp("initialize", {"protocolVersion": "2025-06-18", "capabilities": {}, "clientInfo": {"name": "actovo-docker-check", "version": "0"}})
    require(init.get("serverInfo", {}).get("name") == "actovo", f"unexpected initialize result: {init}")
    print("initialize ok")

    print("==> MCP tools/list")
    tools = mcp("tools/list", request_id=2).get("tools", [])
    tool_names = {tool.get("name") for tool in tools if isinstance(tool, dict)}
    require("workspace_context" in tool_names, f"workspace_context not exposed; tools={sorted(tool_names)}")
    require(len(tools) == len(tool_names) == 19, f"expected 19 distinct ACTOVO tools: {sorted(tool_names)}")
    require(not any(name.startswith("browser_") for name in tool_names), "built-in browser tools are unavailable in ACTOVO")
    print(f"tools/list ok ({len(tool_names)} tools)")

    print("==> MCP tools/call workspace_context")
    context = tool_call("workspace_context", {}, request_id=3)
    runtime = context.get("runtime", {})
    require(runtime.get("version") == health.get("version"), f"runtime version does not match healthz: {context}")
    require(runtime.get("path_model"), f"runtime path_model missing: {context}")
    print(f"workspace_context ok (os={runtime.get('os')}, arch={runtime.get('arch')})")

    print("ACTOVO Docker check ok")
except Exception as exc:
    print(f"ACTOVO Docker check failed: {exc}", file=sys.stderr)
    if "HTTP 401" in str(exc):
        print("hint: set ACTOVO_AUTH_TOKEN to the same bearer token used by the running container.", file=sys.stderr)
    else:
        print("hint: ensure docker compose is running and ACTOVO_SMOKE_URL points at the published ACTOVO port.", file=sys.stderr)
    sys.exit(1)
PY
