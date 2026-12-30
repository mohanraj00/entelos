#!/usr/bin/env python3
"""Run the same #317 vectors through the Go WASM bridge in Chromium."""
import argparse
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import threading

WEB = Path(__file__).resolve().parent
ROOT = WEB.parents[3]
sys.path.insert(0, str(ROOT / 'src' / 'cel-handoff' / 'web'))
from browser_check import find_browser, serve  # noqa: E402


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--module', type=Path, required=True)
    p.add_argument('--wasm-exec', type=Path, required=True)
    p.add_argument('--work', type=Path, required=True)
    p.add_argument('--out', type=Path, required=True)
    p.add_argument('--timeout', type=float, default=180)
    a = p.parse_args()
    a.work.mkdir(parents=True)
    browser = find_browser(None)
    if not browser:
        a.out.write_text(json.dumps({'status': 'failed', 'errors': ['no Chromium browser found']})+'\n')
        return 1
    vectors = (WEB.parent / 'vectors' / 'consumer-cases.json').read_bytes()
    files = {name: (WEB / name).read_bytes() for name in ('browser-check.html', 'browser-check.mjs', 'entelos-consumer.mjs')}
    files.update({'wasm_exec.js': a.wasm_exec.read_bytes(), 'module.wasm': a.module.read_bytes(), 'consumer-cases.json': vectors})
    received = {'event': threading.Event()}
    server = serve(files, received)
    url = 'http://127.0.0.1:%d/' % server.server_address[1]
    version = subprocess.run([browser, '--version'], capture_output=True, text=True, timeout=60).stdout.strip()
    args = [browser, '--headless=new', '--no-first-run', '--no-default-browser-check', '--disable-extensions', '--disable-gpu',
            '--user-data-dir=%s' % (a.work / 'profile'), url]
    if os.environ.get('ENTELOS_BROWSER_NO_SANDBOX') == '1':
        args.insert(1, '--no-sandbox')
    with open(a.work / 'browser.log', 'wb') as log:
        process = subprocess.Popen(args, stdout=log, stderr=log, start_new_session=True)
        try:
            received['event'].wait(a.timeout)
        finally:
            try:
                os.killpg(process.pid, signal.SIGTERM)
                process.wait(timeout=30)
            except (ProcessLookupError, subprocess.TimeoutExpired):
                os.killpg(process.pid, signal.SIGKILL)
                process.wait()
            server.shutdown()
    result = received.get('result')
    errors = ['page returned no result'] if result is None else list(result['errors'])
    cases = json.loads(vectors)['cases']
    observed = [] if result is None else result['cases']
    if [c['name'] for c in observed] != [c['name'] for c in cases]:
        errors.append('missing, extra, duplicate or reordered case identity')
    else:
        for expected, actual in zip(cases, observed):
            if actual['actual'] != expected['expect']:
                errors.append(expected['name']+': result differs')
    a.out.write_text(json.dumps({'status': 'failed' if errors else 'passed', 'errors': errors, 'version': version, 'result': result}, indent=1)+'\n')
    return 1 if errors else 0


if __name__ == '__main__':
    sys.exit(main())
