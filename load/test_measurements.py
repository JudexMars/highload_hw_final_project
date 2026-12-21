import tempfile
import unittest
from pathlib import Path

from availability import valid_analysis
from summary import finalize, summarize


class MeasurementTests(unittest.TestCase):
    def test_validate_get(self):
        sample = dict(timestamp=1, cpu=60.0, rps=300, samples=50, anomaly=False,
                      forecast_cpu=50, forecast_rps=310.5)
        self.assertTrue(valid_analysis(sample))
        for bad in [{"anomaly": None}, dict(sample, anomaly=0), dict(sample, samples=49),
                    dict(sample, timestamp=False), dict(sample, rps=float("inf")),
                    dict(sample, forecast_cpu=-1), dict(sample, forecast_rps=None)]:
            with self.subTest(payload=bad):
                self.assertFalse(valid_analysis(bad))

    def test_incomplete_or_short_run(self):
        with tempfile.TemporaryDirectory() as tmp:
            directory = Path(tmp)
            for name, value in (("start", "15"), ("stop500", "18"), ("stop1100", "24")):
                (directory / (name + ".txt")).write_text(value)
            for rate in (500, 1100):
                (directory / f"load-{rate}.log").write_text(
                    f"Monotonic duration: 3.000 s, requests: {rate*3}, failures: 0, throughput: {rate} req/s\n")
            (directory / "scaling.log").write_text("12:00Z\nanalyzer cpu\nanalyzer 2/2 2 2\n")
            rows = "elapsed_s,status,latency_ms\n0,200,1\n5,invalid,3\n"
            probes = directory / "availability.csv"
            probes.write_text(rows)
            with self.assertRaisesRegex(ValueError, "not a completed"):
                summarize(directory)
            with self.assertRaisesRegex(ValueError, "span both"):
                finalize(directory)
            self.assertFalse((directory / "COMPLETE").exists())
            probes.write_text(rows + "7,200,2\n")
            for name in ("cache.log", "parallel-cache.log"):
                (directory / name).write_text("Mean latency reduction: 25.00%")
            phase = directory / "load-1100.log"
            complete_log = phase.read_text()
            phase.write_text("starting")
            with self.assertRaisesRegex(ValueError, "Missing final"):
                finalize(directory)
            self.assertFalse((directory / "COMPLETE").exists())
            phase.write_text(complete_log)
            output = finalize(directory)
            self.assertEqual(summarize(directory), output)
            with self.assertRaisesRegex(ValueError, "already"):
                finalize(directory)
            self.assertIn("2/3 OK (66.67%)", output)
            self.assertIn("12:00Z  analyzer  READY 2/2", output)
