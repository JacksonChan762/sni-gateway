"""Test the installer without starting real containers."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest


INSTALLER = Path(__file__).resolve().parents[2] / 'sni-gateway.sh'
SINGBOX_SOURCE = Path(__file__).resolve().parents[2] / 'backend/internal/docker/singbox.go'
SINGBOX_IMAGE = re.search(r'const SingBoxImage = "([^"]+)"', SINGBOX_SOURCE.read_text()).group(1)


class InstallTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.repo = self.root / 'deployment'
        self.repo.mkdir()
        shutil.copy(INSTALLER, self.repo / 'sni-gateway.sh')
        image_source = self.repo / 'backend/internal/docker/singbox.go'
        image_source.parent.mkdir(parents=True)
        shutil.copy(SINGBOX_SOURCE, image_source)
        binaries = self.root / 'bin'
        binaries.mkdir()
        fake_docker = binaries / 'docker'
        fake_docker.write_text('''#!/usr/bin/env bash
printf '%s\\n' "$*" >> "$DOCKER_LOG"
if [[ "$*" == 'compose pull backend' && "${FAIL_PULL:-}" == 1 ]]; then exit 1; fi
if [[ "$*" == 'compose up -d --no-build --remove-orphans --wait --wait-timeout 180' && "${FAIL_UP:-}" == 1 ]]; then exit 1; fi
''')
        fake_docker.chmod(0o755)
        self.log = self.root / 'docker.log'
        self.env = dict(os.environ, PATH=str(binaries) + os.pathsep + os.environ['PATH'],
                        DOCKER_LOG=str(self.log))

    def install(self, *args):
        return subprocess.run(['bash', 'sni-gateway.sh', 'install', *args], cwd=self.repo,
                              env=self.env, text=True, capture_output=True)

    def test_first_install_creates_private_credentials_and_waits(self):
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        env_file = self.repo / '.env'
        content = env_file.read_text()
        self.assertEqual(env_file.stat().st_mode & 0o777, 0o600)
        self.assertRegex(content, r'JWT_SECRET=[0-9a-f]{64}\n')
        self.assertRegex(content, r'ADMIN_PASSWORD=[0-9a-f]{48}\n')
        self.assertIn('\nGEOIP_AUTO_UPDATE=true\n', content)
        self.assertNotIn('CONTROL_D_API_TOKEN', content)
        self.assertIn('docs/ACCESS-CONTROL.md', result.stdout)
        self.assertIn('country-only access is not private authentication', result.stdout)
        self.assertNotIn(content.split('ADMIN_PASSWORD=')[1].splitlines()[0], result.stdout)
        calls = self.log.read_text().splitlines()
        self.assertEqual(calls[:5], [
            'compose version', 'compose config --quiet',
            f'image inspect {SINGBOX_IMAGE}',
            'compose pull backend',
            'compose up -d --no-build --remove-orphans --wait --wait-timeout 180',
        ])
        self.assertEqual(len(calls), 7)
        self.assertIn('SELECT name FROM exits', calls[5])
        self.assertIn('UPDATE exits SET status', calls[6])

    def test_pull_failure_never_builds_or_starts(self):
        self.env['FAIL_PULL'] = '1'
        self.assertNotEqual(self.install().returncode, 0)
        calls = self.log.read_text().splitlines()
        self.assertIn('compose pull backend', calls)
        self.assertFalse(any('build' in call or 'up -d' in call for call in calls))

    def test_explicit_source_build_uses_local_tag(self):
        result = self.install('--source-build')
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.log.read_text()
        self.assertIn('build --pull -f backend/Dockerfile -t sni-gateway-local:dev .', calls)
        self.assertNotIn('compose pull backend', calls)

    def test_existing_credentials_are_preserved(self):
        control_d_token = 'test-control-d-token'
        content = ('JWT_SECRET=' + 'x' * 40 + '\nADMIN_PASSWORD=' + 'y' * 20 +
                   '\nCONTROL_D_API_TOKEN=' + control_d_token + '\n')
        (self.repo / '.env').write_text(content)
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((self.repo / '.env').read_text(), content)
        self.assertNotIn(control_d_token, result.stdout + result.stderr)

    def test_install_uses_image_from_backend_source(self):
        image_source = self.repo / 'backend/internal/docker/singbox.go'
        image_source.write_text(image_source.read_text().replace(
            SINGBOX_IMAGE, 'registry.example/sing-box:test'))
        result = self.install()
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.log.read_text()
        self.assertIn('image inspect registry.example/sing-box:test', calls)
        self.assertNotIn(f'image inspect {SINGBOX_IMAGE}', calls)

    def test_install_fails_when_image_source_is_missing(self):
        (self.repo / 'backend/internal/docker/singbox.go').unlink()
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('singbox.go', result.stderr)
        self.assertNotIn('compose up', self.log.read_text())

    def test_example_credentials_are_rejected(self):
        (self.repo / '.env').write_text('JWT_SECRET=replace-with-a-long-random-secret\nADMIN_PASSWORD=admin\n')
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        self.assertIn('JWT_SECRET', result.stderr)
        self.assertNotIn('compose up', self.log.read_text())

    def test_start_failure_keeps_credentials_for_retry(self):
        self.env['FAIL_UP'] = '1'
        result = self.install()
        self.assertNotEqual(result.returncode, 0)
        content = (self.repo / '.env').read_text()
        self.assertIn('Installation did not complete', result.stderr)
        del self.env['FAIL_UP']
        self.assertEqual(self.install().returncode, 0)
        self.assertEqual((self.repo / '.env').read_text(), content)


if __name__ == '__main__':
    unittest.main()
