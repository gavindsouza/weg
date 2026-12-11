"""Stands in for Frappe's bench helper: writes what it was started with.

The record goes to the file named by WEG_STUB_BENCH_OUT, and the exit status
is WEG_STUB_BENCH_EXIT (0 when unset).
"""

import json
import os
import sys

if __name__ == "__main__":
    seen = {
        "argv": sys.argv[1:],
        "cwd": os.getcwd(),
        "launch_env_left": "WEG_FRAPPE_ARGV" in os.environ,
    }
    with open(os.environ["WEG_STUB_BENCH_OUT"], "w") as out:
        json.dump(seen, out)
    sys.exit(int(os.environ.get("WEG_STUB_BENCH_EXIT", "0")))
