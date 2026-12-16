"""Exercise protocol and transport failures without a provider or platform token."""

import io
import json
import unittest
from contextlib import redirect_stdout
from http.client import IncompleteRead
from unittest.mock import patch

import probe


def chat(delta, reason, *, done=True):
    frame = {"choices": [{"delta": delta, "finish_reason": reason}]}
    data = "data: " + json.dumps(frame) + "\n\n"
    return io.BytesIO((data + ("data: [DONE]\n\n" if done else "")).encode())


@patch.object(probe, "tls", None, create=True)
@patch.object(probe, "open_local")
class ProbeTests(unittest.TestCase):
    def test_tool_stream_both_turns(self, request):
        tool = {
            "index": 0,
            "id": "c",
            "function": {"name": "read_number", "arguments": '{"key":"test"}'},
        }
        request.side_effect = [
            chat({"tool_calls": [tool]}, "tool_calls"),
            chat({"content": "73491"}, "stop"),
        ]
        probe.tool("m", 1, True)
        self.assertEqual(
            [call.args[1]["stream"] for call in request.call_args_list], [True, True]
        )

    def test_truncation_and_finish_reason(self, request):
        for reason, done in [("tool_calls", False), (None, True)]:
            request.return_value = chat({"tool_calls": []}, reason, done=done)
            with self.assertRaises(AssertionError):
                probe.reply("chat/completions", {"stream": True}, tools=True)

    def test_failed_or_wrong_answer(self, request):
        for status, text in [
            ("failed", "OK"),
            ("completed", "BROKEN"),
            ("completed", "NOT OK"),
        ]:
            body = {
                "status": status,
                "usage": {"output_tokens": 1},
                "output": [
                    {
                        "type": "message",
                        "content": [{"type": "output_text", "text": text}],
                    }
                ],
            }
            request.return_value = io.BytesIO(json.dumps(body).encode())
            with self.assertRaises(AssertionError):
                probe.text("m", 2, False)

    def test_responses_marker_uses_only_answer_text(self, request):
        reasoning = {
            "type": "reasoning",
            "content": [{"type": "reasoning_text", "text": "OK"}],
        }
        message = {
            "type": "message",
            "content": [{"type": "output_text", "text": "OK"}],
        }
        for output, expected in [([reasoning], ""), ([reasoning, message], "OK")]:
            body = {"status": "completed", "usage": {"output_tokens": 1}, "output": output}
            request.return_value = io.BytesIO(json.dumps(body).encode())
            self.assertEqual(probe.answer("responses", {}), expected)

    def test_interrupted_transport(self, request):
        request.side_effect = IncompleteRead(b"private")
        with redirect_stdout(io.StringIO()) as out:
            self.assertFalse(probe.run(("m", 0, "text", True)))
        self.assertEqual(json.loads(out.getvalue())["result"], "IncompleteRead")
        self.assertNotIn("private", out.getvalue())
