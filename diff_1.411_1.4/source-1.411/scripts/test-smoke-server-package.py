"""Check release smoke port isolation without launching any server or game."""
import importlib.util
import json
from pathlib import Path
import socket
import tempfile
import unittest

spec = importlib.util.spec_from_file_location('smoke_server_package', Path(__file__).with_name('smoke-server-package.py'))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


class SmokePortIsolationTests(unittest.TestCase):
    def setUp(self):
        self.scratch = tempfile.TemporaryDirectory(prefix='qqt-smoke-ports-')
        self.addCleanup(self.scratch.cleanup)
        self.root = Path(self.scratch.name).resolve()
        self.package = self.root/'package'
        self.output = self.root/'validation'
        self.output.mkdir()
        self.config_path = self.package/'configs/server-directory-local-ui.json'
        self.config_path.parent.mkdir(parents=True)
        for relative in ('runtime/client-patched', 'runtime/onnxruntime/windows-amd64'):
            (self.package/relative).mkdir(parents=True)
        for relative in ('runtime/model.onnx', 'runtime/model.onnx.json',
                         'runtime/onnxruntime/windows-amd64/onnxruntime.dll'):
            (self.package/relative).write_bytes(b'isolated fixture')
        smoke.write_json(self.package/'configs/gm-settings.json', {})
        self.source = {
            'client_root': '../runtime/client-patched',
            'gm_settings_path': 'gm-settings.json',
            'gm_http_address': '127.0.0.1:18100',
            'activity_content_http_address': '127.0.0.1:18101',
            'listeners': [{'network': network, 'address': '0.0.0.0:18000'} for network in ('tcp', 'udp')],
            'directory_hall': {'server_ip': '192.0.2.1', 'server_port': 18000, 'server_udp_port': 18000},
            'competitive_ai': {'enabled': True, 'backend': 'onnxruntime', 'model_path': '../runtime/model.onnx'},
        }

    def prepare(self):
        smoke.write_json(self.config_path, self.source)
        before = smoke.snapshot(self.package)
        path, config, reservations = smoke.prepare_config(self.package, self.output)
        for reservation in reservations:
            self.addCleanup(reservation.close)
        self.assertEqual(smoke.snapshot(self.package), before)
        self.assertEqual(json.loads(path.read_text('utf-8')), config)
        return config, reservations

    def test_busy_content_port_uses_distinct_reserved_loopback_port(self):
        # Reproduce the release failure with a real occupied TCP port. The
        # original listener must remain alive and owned by this test throughout.
        busy = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
        self.addCleanup(busy.close)
        busy.bind(('127.0.0.1', 0))
        busy.listen()
        old_port = busy.getsockname()[1]
        self.source['activity_content_http_address'] = f'127.0.0.1:{old_port}'
        config, reservations = self.prepare()
        host, value = config['activity_content_http_address'].rsplit(':', 1)
        self.assertEqual(host, '127.0.0.1')
        self.assertNotEqual(int(value), old_port)
        self.assertNotEqual(config['activity_content_http_address'], config['gm_http_address'])
        self.assertIn((host, int(value)), [sock.getsockname() for sock in reservations])
        self.assertEqual(busy.getsockname(), ('127.0.0.1', old_port))
        hall_tcp, hall_udp = config['listeners']
        self.assertEqual(hall_tcp['address'], f"127.0.0.1:{config['directory_hall']['server_port']}")
        self.assertEqual(hall_udp['address'], f"127.0.0.1:{config['directory_hall']['server_udp_port']}")
        tcp_ports = [sock.getsockname()[1] for sock in reservations if sock.type == socket.SOCK_STREAM]
        self.assertEqual(len(tcp_ports), len(set(tcp_ports)))

    def test_disabled_content_service_stays_disabled(self):
        self.source['activity_content_http_address'] = ''
        config, reservations = self.prepare()
        self.assertEqual(config['activity_content_http_address'], '')
        self.assertEqual(len(reservations), 3)  # TCP/UDP hall and GM only.

    def test_absent_content_setting_does_not_enable_a_new_service(self):
        del self.source['activity_content_http_address']
        config, reservations = self.prepare()
        self.assertNotIn('activity_content_http_address', config)
        self.assertEqual(len(reservations), 3)


if __name__ == '__main__':
    unittest.main()
