"""Exercise session status and cleanup without creating any resources."""

import io
import unittest
from contextlib import redirect_stderr
from types import SimpleNamespace
from unittest.mock import call, patch

import session


@patch.object(session, "api")
class SessionTests(unittest.TestCase):
    def test_marker(self, api):
        for text, interrupted in [
            ("OK", True),
            ("NOT OK", False),
            ("warning\nOK", False),
        ]:
            payload = {"text": text, "interrupted": interrupted}
            api.return_value = {
                "events": [
                    {
                        "event_type": "message_complete",
                        "payload": payload,
                        "sequence_no": 5,
                    }
                ]
            }
            if text.startswith("warning"):
                self.assertEqual(session.wait_for_marker("run", "OK"), 5)
            else:
                with self.assertRaises(RuntimeError):
                    session.wait_for_marker("run", "OK")

    def test_cleanup_preserves_failure(self, api):
        options = SimpleNamespace(
            framework="codex", mode="autonomous", model="m", propagation_seconds=0
        )
        api.side_effect = [
            {"id": "a"},
            {"id": "r"},
            RuntimeError("probe error"),
            OSError(),
            OSError(),
        ]
        with (
            redirect_stderr(io.StringIO()) as err,
            self.assertRaisesRegex(RuntimeError, "probe error"),
        ):
            session.check(options)
        self.assertEqual(
            api.call_args_list[-2:],
            [call("runs/r", delete=True), call("agent-types/a", delete=True)],
        )
        self.assertEqual(err.getvalue().count("cleanup failed"), 2)
