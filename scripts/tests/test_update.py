"""Exercise update control flow with real local Git repos and a fake Docker CLI."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[2] / 'sni-gateway.sh'
SINGBOX_SOURCE = Path(__file__).resolve().parents[2] / 'backend/internal/docker/singbox.go'
SINGBOX_IMAGE = re.search(r'const SingBoxImage = "([^"]+)"', SINGBOX_SOURCE.read_text()).group(1)


class UpdateTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.env = dict(os.environ, GIT_CONFIG_NOSYSTEM='1',
                        GIT_AUTHOR_NAME='Test', GIT_AUTHOR_EMAIL='test@example.com',
                        GIT_COMMITTER_NAME='Test', GIT_COMMITTER_EMAIL='test@example.com')
        self.remote = self.root / 'remote'
        self.repo = self.root / 'deployment'
        self.run_cmd('git', 'init', '--initial-branch=main', str(self.remote))
        shutil.copy(SCRIPT, self.remote / 'sni-gateway.sh')
        image_source = self.remote / 'backend/internal/docker/singbox.go'
        image_source.parent.mkdir(parents=True)
        shutil.copy(SINGBOX_SOURCE, image_source)
        (self.remote / '.gitignore').write_text('/backups/\n/.env\n')
        self.run_cmd('git', '-C', str(self.remote), 'add', '.')
        self.run_cmd('git', '-C', str(self.remote), 'commit', '-m', 'initial')
        self.run_cmd('git', 'clone', str(self.remote), str(self.repo))
        binaries = self.root / 'bin'
        binaries.mkdir()
        fake = binaries / 'docker'
        fake.write_text('''#!/usr/bin/env bash
printf '%s\\n' "$*" >> "$DOCKER_LOG"
if [[ "$*" == 'compose config --images backend' ]]; then echo "${SNI_GATEWAY_IMAGE:-example:v1}"; fi
if [[ "$*" == 'compose ps -q backend' ]]; then echo old-container; fi
if [[ "$*" == 'inspect --format {{.Image}} old-container' ]]; then echo sha256:fixture; fi
if [[ "$*" == *pg_dump* ]]; then
  [[ "${FAIL_STEP:-}" != backup ]] || exit 1
  echo database-backup
fi
if [[ "$*" == 'compose pull backend' && "${FAIL_STEP:-}" == pull ]]; then exit 1; fi
if [[ "$*" == *'up -d'* && "${FAIL_STEP:-}" == health ]]; then exit 1; fi
''')
        fake.chmod(0o755)
        self.log = self.root / 'docker.log'
        self.env.update(PATH=str(binaries) + os.pathsep + os.environ['PATH'], DOCKER_LOG=str(self.log))

    def run_cmd(self, *args):
        return subprocess.run(args, env=self.env, text=True, capture_output=True, check=True)

    def update(self, mode='--apply', *args):
        return subprocess.run(['bash', 'sni-gateway.sh', 'update', mode, *args], cwd=self.repo,
                              env=self.env, text=True, capture_output=True)

    def advance(self):
        (self.remote / 'new-file').write_text('new revision')
        self.run_cmd('git', '-C', str(self.remote), 'add', '.')
        self.run_cmd('git', '-C', str(self.remote), 'commit', '-m', 'update')

    def test_check_does_not_change_head_or_call_docker(self):
        self.advance()
        before = self.run_cmd('git', '-C', str(self.repo), 'rev-parse', 'HEAD').stdout
        result = self.update('--check')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('Update available', result.stdout)
        self.assertEqual(before, self.run_cmd('git', '-C', str(self.repo), 'rev-parse', 'HEAD').stdout)
        self.assertFalse(self.log.exists())

    def test_dirty_checkout_refused(self):
        (self.repo / 'local-work').write_text('keep me')
        self.assertNotEqual(self.update().returncode, 0)
        self.assertEqual((self.repo / 'local-work').read_text(), 'keep me')
        self.assertFalse(self.log.exists())

    def test_success_backup_and_idempotence(self):
        self.advance()
        env_file = self.repo / '.env'
        control_d_token = 'test-control-d-token'
        env_content = f'CONTROL_D_API_TOKEN={control_d_token}\n'
        env_file.write_text(env_content)
        result = self.update()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('docs/ACCESS-CONTROL.md', result.stdout)
        self.assertIn('country-only access is not private authentication', result.stdout)
        self.assertEqual(env_file.read_text(), env_content)
        self.assertNotIn(control_d_token, result.stdout + result.stderr)
        self.assertTrue((self.repo / 'new-file').exists())
        self.assertTrue((self.repo / '.git/sni-deployed-revision').exists())
        backups = list((self.repo / 'backups').glob('*/database.dump'))
        self.assertEqual(len(backups), 1)
        self.assertEqual(backups[0].read_text(), 'database-backup\n')
        self.assertEqual(backups[0].stat().st_mode & 0o777, 0o600)
        calls = self.log.read_text()
        self.assertLess(calls.index('pg_dump'), calls.index('compose pull backend'))
        self.assertEqual(self.update().returncode, 0)
        self.assertEqual(self.log.read_text().count('compose pull backend'), 1)

    def test_pin_change_at_same_revision_preserves_previous_image(self):
        self.assertEqual(self.update().returncode, 0)
        self.env['SNI_GATEWAY_IMAGE'] = 'registry.example/app@sha256:' + 'a' * 64
        result = self.update()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.log.read_text().count('compose pull backend'), 2)
        for backup in (self.repo / 'backups').iterdir():
            tag = (backup / 'backend-image').read_text().strip()
            self.assertIn('image tag sha256:fixture ' + tag, self.log.read_text())

    def test_source_update_keeps_release_tag_separate(self):
        result = self.update('--source-build', '--apply')
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.log.read_text()
        self.assertIn('build --pull -f backend/Dockerfile -t sni-gateway-local:dev .', calls)
        self.assertNotIn('compose pull backend', calls)

    def test_update_uses_image_from_new_revision(self):
        image_source = self.remote / 'backend/internal/docker/singbox.go'
        image_source.write_text(image_source.read_text().replace(
            SINGBOX_IMAGE, 'registry.example/sing-box:next'))
        self.run_cmd('git', '-C', str(self.remote), 'add', '.')
        self.run_cmd('git', '-C', str(self.remote), 'commit', '-m', 'update image')
        result = self.update()
        self.assertEqual(result.returncode, 0, result.stderr)
        calls = self.log.read_text()
        self.assertIn('image inspect registry.example/sing-box:next', calls)
        self.assertNotIn(f'image inspect {SINGBOX_IMAGE}', calls)

    def test_backup_failure_does_not_advance_source(self):
        self.advance()
        self.env['FAIL_STEP'] = 'backup'
        self.assertNotEqual(self.update().returncode, 0)
        self.assertFalse((self.repo / 'new-file').exists())
        self.assertNotIn('compose pull backend', self.log.read_text())

    def test_failed_pull_and_health_can_retry(self):
        for step in ('pull', 'health'):
            with self.subTest(step=step):
                self.env['FAIL_STEP'] = step
                self.assertNotEqual(self.update().returncode, 0)
                self.assertFalse((self.repo / '.git/sni-deployed-revision').exists())
        del self.env['FAIL_STEP']
        self.assertEqual(self.update().returncode, 0)
        self.assertTrue((self.repo / '.git/sni-deployed-revision').exists())

    def test_local_commits_refused(self):
        self.run_cmd('git', '-C', str(self.repo), 'commit', '--allow-empty', '-m', 'local')
        self.assertNotEqual(self.update().returncode, 0)
        self.assertFalse(self.log.exists())


if __name__ == '__main__':
    unittest.main()
