"""Check daily orchestration without starting workers or touching production data."""
import json
import tempfile
import unittest
from contextlib import ExitStack
from pathlib import Path
from unittest.mock import patch

from scripts import update_pipeline as pipeline


class DailyPipelineTests(unittest.TestCase):
    def run_mock_pipeline(self, *, ready=False, fail=None, resume=None):
        executed = []
        snapshots = []

        def run_step(state, index, log):
            item = state['steps'][index]
            executed.append(item['id'])
            item['status'] = 'failed' if item['id'] == fail else 'done'
            return item['id'] != fail

        def super_commands(day):
            if resume is None:
                self.assertEqual(executed, ['sync_sde', 'killmail_archive_refresh'])
            return (None if ready else [['python', f'super-{i}.py'] for i in range(4)]), {}

        with tempfile.TemporaryDirectory() as tmp, ExitStack() as stack:
            root = Path(tmp)
            for key, value in {
                'RUN_DIR': root / 'run', 'HISTORY_DIR': root / 'history',
                'LOG_DIR': root / 'logs', 'LOCK_PATH': root / 'run/lock',
                'STATUS_PATH': root / 'status.json',
            }.items():
                stack.enter_context(patch.object(pipeline, key, value))
            stack.enter_context(patch.object(pipeline, 'validate_scripts'))
            stack.enter_context(patch.object(pipeline, 'write_state', side_effect=lambda state: snapshots.append(state.copy())))
            stack.enter_context(patch.object(pipeline, 'archive_state'))
            stack.enter_context(patch.object(pipeline, 'run_step', side_effect=run_step))
            resolve = stack.enter_context(patch.object(pipeline, 'superintel_commands', side_effect=super_commands))
            if resume:
                pipeline.STATUS_PATH.write_text(json.dumps(resume))
                failed = next(s['id'] for s in resume['steps'] if s['status'] == 'failed')
                result = pipeline.run_pipeline('weekly', 'admin', resume['run_id'], failed)
                failed_index = next(i for i, s in enumerate(resume['steps']) if s['id'] == failed)
                if failed_index > max(i for i, s in enumerate(resume['steps']) if s['group'] == 'superintel'):
                    resolve.assert_not_called()
            else:
                result = pipeline.run_pipeline('scheduled', 'test')
        return result, executed, snapshots[-1]

    def test_full_order_and_price_options(self):
        result, executed, state = self.run_mock_pipeline()
        steps = pipeline.weekly_steps()
        self.assertEqual(result, 0)
        self.assertEqual(executed, [step['id'] for step in steps])
        self.assertEqual(executed[-5:], ['killmail_missing_prices', 'killmail_missing_values', 'killmail_price_recovery', 'killmail_rankings', 'combat_support'])
        self.assertEqual(steps[-5]['command'][-2:], ['--refresh-days', '0'])
        self.assertEqual(steps[-2]['command'][-1], '--incremental-only')
        self.assertEqual(Path(steps[-1]['command'][1]).name, 'recalculate_combat_support.py')
        self.assertEqual(len(steps[1]['command']), 2)  # All imported history; no date limits.
        self.assertEqual(state['scheduled_time'], '14:30')

    def test_superintel_ready_still_runs_other_jobs(self):
        result, executed, state = self.run_mock_pipeline(ready=True)
        self.assertEqual(result, 0)
        self.assertEqual(executed, [s['id'] for s in pipeline.weekly_steps() if s['group'] != 'superintel'])
        self.assertTrue(all(s['status'] == 'skipped' for s in state['steps'] if s['group'] == 'superintel'))

    def test_archive_failure_stops_before_superintel(self):
        result, executed, _ = self.run_mock_pipeline(fail='killmail_archive_refresh')
        self.assertEqual(result, 1)
        self.assertEqual(executed, ['sync_sde', 'killmail_archive_refresh'])

    def test_price_failure_does_not_calculate_values(self):
        result, executed, _ = self.run_mock_pipeline(fail='killmail_missing_prices')
        self.assertEqual(result, 1)
        self.assertEqual(executed[-1], 'killmail_missing_prices')
        self.assertNotIn('killmail_missing_values', executed)

    def test_valuation_failure_does_not_start_recovery(self):
        result, executed, _ = self.run_mock_pipeline(fail='killmail_missing_values')
        self.assertEqual(result, 1)
        self.assertEqual(executed[-1], 'killmail_missing_values')
        self.assertNotIn('killmail_price_recovery', executed)

    def test_rankings_failure_does_not_start_combat_sync(self):
        result, executed, _ = self.run_mock_pipeline(fail='killmail_rankings')
        self.assertEqual(result,1)
        self.assertNotIn('combat_support',executed)

    def test_combat_failure_is_reported_by_pipeline(self):
        result, executed, state = self.run_mock_pipeline(fail='combat_support')
        self.assertEqual(result,1)
        self.assertEqual(executed[-1],'combat_support')
        self.assertEqual(state['pipeline_status'],'failed')

    def test_resume_only_runs_failed_prices_and_following_steps(self):
        _, _, failed = self.run_mock_pipeline(fail='killmail_missing_prices')
        failed['target_day'] = '2026-11-29'
        failed['steps'][0]['metrics'] = {'sde_tables_done': 2}
        result, executed, state = self.run_mock_pipeline(resume=failed)
        self.assertEqual(result, 0)
        self.assertEqual(executed, ['killmail_missing_prices', 'killmail_missing_values',
                                   'killmail_price_recovery', 'killmail_rankings', 'combat_support'])
        self.assertEqual(state['steps'][0], failed['steps'][0])
        self.assertEqual(state['target_day'], '2026-11-29')
        self.assertEqual(state['run_id'], failed['run_id'])
        self.assertEqual(state['started_at'], failed['started_at'])
        self.assertEqual(state['mode'], 'scheduled')
        self.assertEqual(state['resume_count'], 1)
        self.assertIsNone(state['last_error'])

    def test_resume_stops_again_on_a_real_failure(self):
        _, _, failed = self.run_mock_pipeline(fail='killmail_missing_prices')
        result, executed, state = self.run_mock_pipeline(resume=failed, fail='killmail_missing_prices')
        self.assertEqual(result, 1)
        self.assertEqual(executed, ['killmail_missing_prices'])
        self.assertEqual(state['steps'][-1]['status'], 'blocked')

    def test_resume_from_first_step_or_inside_superintel_keeps_order(self):
        ids = [s['id'] for s in pipeline.weekly_steps()]
        for failed_id in ('sync_sde', 'superintel_build_events'):
            with self.subTest(failed_id=failed_id):
                _, _, failed = self.run_mock_pipeline(fail=failed_id)
                result, executed, state = self.run_mock_pipeline(resume=failed)
                self.assertEqual(result, 0)
                self.assertEqual(executed, ids[ids.index(failed_id):])
                self.assertTrue(all(s['status'] == 'done' for s in state['steps']))

    def test_resume_rejects_stale_runs_and_incomplete_predecessors(self):
        _, _, failed = self.run_mock_pipeline(fail='killmail_missing_prices')
        for run_id, step_id in (('another_run', 'killmail_missing_prices'),
                                (failed['run_id'], 'combat_support')):
            with self.assertRaises(pipeline.PipelineError):
                pipeline.prepare_resume(failed, pipeline.weekly_steps(), run_id, step_id)
        failed['steps'][0]['status'] = 'waiting'
        with self.assertRaises(pipeline.PipelineError):
            pipeline.prepare_resume(failed, pipeline.weekly_steps(), failed['run_id'], 'killmail_missing_prices')

    def test_timer_uses_paris_timezone(self):
        timer = (Path(__file__).resolve().parents[1] / 'deploy/eveosint-update.timer').read_text()
        self.assertIn('OnCalendar=*-*-* 14:30:00 Europe/Paris', timer)


if __name__ == '__main__':
    unittest.main()
