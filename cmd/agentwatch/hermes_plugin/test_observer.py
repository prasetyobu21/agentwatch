import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, HTTPServer
from unittest.mock import Mock, patch

import __init__ as plugin


class ObserverTests(unittest.TestCase):
    def setUp(self):
        self.hooks = {}
        ctx = Mock()
        ctx.register_hook.side_effect = self.hooks.__setitem__
        plugin.register(ctx)
        emit_patch = patch.object(plugin, "_emit")
        self.emit = emit_patch.start()
        self.addCleanup(emit_patch.stop)

    def fire(self, event, session_id="session", **extra):
        self.assertIsNone(self.hooks[event](session_id=session_id, **extra))

    def test_waits_take_priority_over_parallel_tools(self):
        self.fire("pre_llm_call", turn_id="turn", user_message="secret")
        self.fire("on_tool_start", turn_id="turn", tool_call_id="one", tool_name="terminal")
        self.fire("on_human_input_request", request_id="q", kind="clarify", prompt="secret")
        self.fire("on_tool_start", turn_id="turn", tool_call_id="two", tool_name="read_file")
        self.fire("on_human_input_request", request_id="p", kind="approval")
        self.fire("post_tool_call", turn_id="turn", tool_call_id="two", result="secret")
        self.fire("on_human_input_resolved", request_id="p")
        self.fire("on_human_input_resolved", request_id="q")
        self.fire("post_tool_call", turn_id="turn", tool_call_id="one")
        self.fire("on_session_end", turn_id="turn", completed=True)

        states = [call.args[1] for call in self.emit.call_args_list]
        self.assertEqual(states, [
            "running", "executing_tool", "input_required", "input_required",
            "permission_required", "permission_required", "input_required",
            "executing_tool", "running", "idle",
        ])
        self.assertEqual(self.emit.call_args_list[-3].args[3], "terminal")
        self.assertNotIn("secret", repr(self.emit.call_args_list))

    def test_finalization_preserves_failure_and_other_sessions(self):
        self.fire("pre_llm_call", turn_id="old")
        self.fire("pre_llm_call", turn_id="turn")
        self.fire("pre_llm_call", session_id="other", turn_id="other-turn")
        self.fire("on_session_end", turn_id="old", interrupted=True)
        self.fire("on_session_end", turn_id="turn", interrupted=True)
        self.fire("post_tool_call", turn_id="turn", tool_call_id="late")
        self.emit.assert_called_with("session", "idle", "Turn interrupted", source="hermes-plugin-unfinished")

        self.fire("on_session_end", session_id="other", turn_id="other-turn", failed=True)
        self.fire("on_session_finalize", session_id="other")
        self.emit.assert_called_with("other", "failed", "Turn failed")

        self.fire("pre_llm_call")
        self.fire("on_session_finalize")
        self.emit.assert_called_with("session", "orphaned", "Session ended during a turn")

        self.fire("pre_llm_call")
        self.fire("on_session_end", completed=False)
        self.emit.assert_called_with("session", "idle", "Turn ended", source="hermes-plugin-unfinished")

    def test_session_id_rotation_during_turn(self):
        self.fire("pre_llm_call", turn_id="turn")
        self.fire("on_tool_start", session_id="child", turn_id="turn", tool_call_id="one")
        self.assertEqual(self.emit.call_args.args[:3], ("session", "executing_tool", "Executing tool"))
        self.fire("on_human_input_request", session_id="child", request_id="q", kind="clarify")
        self.assertEqual(self.emit.call_args.args[:3], ("session", "input_required", "Input required"))
        self.fire("on_session_end", session_id="child", turn_id="turn", completed=True)
        self.emit.assert_called_with("session", "idle", "Turn complete")
        self.fire("on_session_finalize", session_id="child")
        self.emit.assert_called_with("session", "idle", "Turn complete")

        self.fire("pre_llm_call", turn_id="next")
        self.fire("on_tool_start", session_id="child", turn_id="next", tool_call_id="two")
        self.fire("on_session_finalize", session_id="child")
        self.emit.assert_called_with("session", "orphaned", "Session ended during a turn")


class DeliveryTests(unittest.TestCase):
    def test_local_wire_payload_and_unavailable_daemon(self):
        received = []

        class Handler(BaseHTTPRequestHandler):
            def do_POST(self):
                received.append((self.path, json.loads(
                    self.rfile.read(int(self.headers["Content-Length"]))
                )))
                self.send_response(202)
                self.end_headers()

            def log_message(self, *_):
                pass

        with HTTPServer(("127.0.0.1", 0), Handler) as server, patch.object(
            plugin, "_SERVER_ADDRESS", f"127.0.0.1:{server.server_port}"
        ):
            worker = threading.Thread(target=server.serve_forever)
            worker.start()
            try:
                plugin._emit("test", "executing_tool", "terminal", "terminal", 123)
            finally:
                server.shutdown()
                worker.join()
            server.server_close()
            plugin._emit("test", "idle", "Turn complete")

        self.assertEqual(received, [("/v1/event", {
            "version": 1, "sessionId": "hermes:test", "agent": "hermes",
            "state": "executing_tool", "confidence": 1, "summary": "terminal",
            "source": "hermes-plugin", "tool": "terminal", "pid": 123,
        })])


if __name__ == "__main__":
    unittest.main()
