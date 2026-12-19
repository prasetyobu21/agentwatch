"""Relay Hermes lifecycle metadata to the local AgentWatch daemon."""

import http.client
import json
import os
import threading


_SERVER_ADDRESS = "{{SERVER_ADDRESS}}"
_PERMISSION_KINDS = {"approval", "sudo"}


def _emit(session_id, state, summary, tool=None, pid=None, *, source="hermes-plugin"):
    event = {
        "version": 1,
        "sessionId": f"hermes:{session_id}",
        "agent": "hermes",
        "state": state,
        "confidence": 1,
        "summary": summary,
        "source": source,
    }
    if tool:
        event["tool"] = tool
    if pid:
        event["pid"] = pid
    # Direct loopback connection avoids proxy resolution and redirect handling.
    connection = http.client.HTTPConnection(_SERVER_ADDRESS, timeout=0.1)
    try:
        connection.request("POST", "/v1/event", json.dumps(event), {"Content-Type": "application/json"})
        connection.getresponse().close()
    except (OSError, http.client.HTTPException):
        pass
    finally:
        connection.close()


class _Turn:
    def __init__(self, session_id, turn_id):
        self.session_id = session_id
        self.id = turn_id
        self.session_aliases = set()
        self.tools = {}
        self.waits = {}

    def report(self):
        session_id = self.session_id
        pid = os.getpid()
        if any(kind in _PERMISSION_KINDS for kind in self.waits.values()):
            _emit(session_id, "permission_required", "Permission required", pid=pid)
        elif self.waits:
            _emit(session_id, "input_required", "Input required", pid=pid)
        elif self.tools:
            tool = next(reversed(self.tools.values()))
            _emit(session_id, "executing_tool", tool or "Executing tool", tool, pid)
        else:
            _emit(session_id, "running", "Running", pid=pid)


def register(ctx):
    turns = {}
    # Hermes may run tool and input callbacks on different threads. Keep state
    # changes and their delivery ordered, including a simultaneous turn end.
    lock = threading.Lock()

    def running_turn(session_id, turn_id):
        turn = turns.get(session_id)
        if turn and (not turn_id or not turn.id or turn.id == turn_id):
            return turn
        # Context compression can rotate the session ID during a turn. Keep
        # updating its original AgentWatch row using the stable turn ID.
        for active in turns.values():
            if turn_id and active.id == turn_id:
                if session_id:
                    active.session_aliases.add(session_id)
                return active
            if not turn_id and session_id in active.session_aliases:
                return active
        return None

    def start_turn(session_id=None, turn_id=None, **_):
        if not session_id:
            return
        with lock:
            turn = turns[session_id] = _Turn(session_id, turn_id)
            turn.report()

    def start_tool(session_id=None, turn_id=None, tool_call_id=None, tool_name=None, **_):
        with lock:
            turn = running_turn(session_id, turn_id)
            if turn and tool_call_id:
                turn.tools[tool_call_id] = tool_name
                turn.report()

    def end_tool(session_id=None, turn_id=None, tool_call_id=None, **_):
        with lock:
            turn = running_turn(session_id, turn_id)
            if turn and tool_call_id in turn.tools:
                del turn.tools[tool_call_id]
                turn.report()

    def start_wait(session_id=None, request_id=None, kind=None, **_):
        with lock:
            turn = running_turn(session_id, None)
            if turn and request_id:
                turn.waits[request_id] = kind
                turn.report()

    def end_wait(session_id=None, request_id=None, **_):
        with lock:
            turn = running_turn(session_id, None)
            if turn and request_id in turn.waits:
                del turn.waits[request_id]
                turn.report()

    def end_turn(session_id=None, turn_id=None, completed=None, interrupted=False, failed=False, **_):
        with lock:
            turn = running_turn(session_id, turn_id)
            if not turn:
                return
            session_id = turn.session_id
            del turns[session_id]
            if interrupted:
                _emit(session_id, "idle", "Turn interrupted", source="hermes-plugin-unfinished")
            elif failed:
                _emit(session_id, "failed", "Turn failed")
            elif completed is False:
                _emit(session_id, "idle", "Turn ended", source="hermes-plugin-unfinished")
            else:
                _emit(session_id, "idle", "Turn complete")

    def finalize_session(session_id=None, **_):
        with lock:
            turn = running_turn(session_id, None)
            if turn:
                del turns[turn.session_id]
                _emit(turn.session_id, "orphaned", "Session ended during a turn")

    for hook, callback in (
        ("pre_llm_call", start_turn),
        ("on_tool_start", start_tool),
        ("post_tool_call", end_tool),
        ("on_human_input_request", start_wait),
        ("on_human_input_resolved", end_wait),
        ("on_session_end", end_turn),
        ("on_session_finalize", finalize_session),
    ):
        ctx.register_hook(hook, callback)
