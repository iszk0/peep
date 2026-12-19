"""Replay observed tap/socket differences without depending on kernel timing."""
import contextlib
import io
import unittest

from stress_netem import check_delivery


class OrderTest(unittest.TestCase):
    def test_observed_pairs(self):
        # IPv6 raw, IPv4 raw, and IPv6 datagram stress traces.
        for tap, reads, count in [
            ([43, 45, 47, 46, 48, 49], [43, 45, 46, 47, 48, 49], 0),
            ([104, 104, 105, 106, 108, 109], [104, 104, 106, 105, 108, 109], 1),
            ([210, 211, 212, 213, 213, 215], [210, 211, 213, 212, 213, 215], 1),
        ]:
            with self.subTest(tap=tap), contextlib.redirect_stdout(io.StringIO()):
                check_delivery("test", tap, reads, range(len(tap)), count)
                with self.assertRaises(AssertionError):
                    check_delivery("test", tap, reads, range(len(tap)), 1-count)

    def test_missing_duplicate_fails(self):
        with self.assertRaises(AssertionError):
            check_delivery("test", [2, 1, 1], [2, 1], [0, 1, 2], 1)
