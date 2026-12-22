import os
import sys
import tempfile
import unittest
from datetime import datetime, timezone

sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
sys.path.insert(0, os.path.dirname(__file__))

import fake_agent  # noqa: E402
from jupyterlab_iglu import agent, magic  # noqa: E402


class AgentTest(unittest.TestCase):
    def setUp(self):
        self.path = os.path.join(tempfile.mkdtemp(), "agent.sock")
        self.server = fake_agent.start(self.path)
        self.addCleanup(self.server.shutdown)

    def test_reads_the_igloo_and_keeps_it_working(self):
        self.server.ready = False
        self.assertIsNone(agent.igloo(self.path))
        self.server.ready = True
        self.assertEqual(agent.igloo(self.path)["name"], "risk-model")
        agent.keep_working(self.path)
        self.assertEqual(agent.data_test("demo-market-data", self.path)["check"], "SELECT 1")
        self.assertEqual(self.server.kept, 1)
        with self.assertRaises(OSError):
            agent.igloo(self.path + ".missing")

    def test_reports_tutorial_steps(self):
        agent.tutorial_step("charting", self.path)
        self.assertEqual(self.server.steps, [{"walkthrough": "jupyter-start", "step": "charting"}])
        with self.assertRaisesRegex(OSError, "No such step"):
            agent.tutorial_step("nope", self.path)


class MagicTest(unittest.TestCase):
    def test_describes_the_igloo(self):
        info = dict(fake_agent.INFO, idle_stop_at="2026-12-20T12:25:00Z")
        text = magic.describe(info, now=datetime(2026, 12, 20, 12, 0, 30, tzinfo=timezone.utc))
        self.assertEqual(text.splitlines(), [
            "risk-model: python-data 2026.12.1, 2 cores, 4 GB memory, 20 GB disk",
            "Idle stop in 25 min.",
            "Data sources:",
            "  demo-market-data (dev, read, ok): DEMO_MARKET_DATA_URL",
        ])
        self.assertEqual(magic.describe(None), "Iglu has not told this igloo about itself yet.")
        self.assertIn("No data sources are attached.", magic.describe(dict(info, sources=[])))


if __name__ == "__main__":
    unittest.main()
