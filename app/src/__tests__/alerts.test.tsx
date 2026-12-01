import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import type { ReactElement } from 'react';
import { vi, type Mock } from 'vitest';

import { api, type AlertRule, type Channel } from '@/api/client';
import { useSession } from '@/auth/session';
import { AlertRuleForm } from '@/components/AlertRuleForm';
import { describeCondition, describeLevel, describeSimple, formatValue, isSimpleRule, ruleToInput, stateColor, validDuration } from '@/lib/alerts';
import { dark, light } from '@/theme';

vi.mock('@/auth/session', () => ({ useSession: vi.fn() }));

const withClient = (ui: ReactElement) => (
  <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>{ui}</QueryClientProvider>
);

describe('alert helpers', () => {
  it('describes the condition, mentioning the hold time only when set', () => {
    expect(describeCondition({ comparator: 'gt', threshold: 10, for_duration: '2m' })).toBe('value > 10 for 2m');
    expect(describeCondition({ comparator: 'lte', threshold: 0, for_duration: '0s' })).toBe('value ≤ 0');
  });

  it('colors states distinctly', () => {
    const colors = (['ok', 'pending', 'firing', 'resolved'] as const).map((s) => stateColor(s, light));
    expect(new Set(colors).size).toBe(4);
    expect(stateColor('firing', dark)).toBe(dark.danger);
  });

  it('validates durations like the server', () => {
    expect(validDuration('5m', false)).toBe(true);
    expect(validDuration('1.5h', false)).toBe(true);
    expect(validDuration('0s', true)).toBe(true);
    expect(validDuration('0s', false)).toBe(false);
    expect(validDuration('', true)).toBe(true);
    expect(validDuration('', false)).toBe(false);
    expect(validDuration('soon', true)).toBe(false);
    expect(validDuration('5', true)).toBe(false);
  });

  it('describes levels and simple rules', () => {
    expect(describeLevel('', false)).toBe('any level');
    expect(describeLevel('error', true)).toBe('error and above');
    expect(describeLevel('fatal', true)).toBe('fatal');
    expect(describeLevel('warning', false)).toBe('warning');
    expect(
      describeSimple({
        services: ['api', 'web'], level: 'error', level_and_above: true, comparator: 'gte', threshold: 5, window: '5m',
        send_logs: true, match_text: 'timeout', exclude_text: '',
      }),
    ).toBe('api, web · ≥ 5 × error and above in 5m · including "timeout" · sends log lines');
  });

  it('formats values', () => {
    expect(formatValue(12)).toBe('12');
    expect(formatValue(0.456)).toBe('0.46');
  });
});

describe('AlertRuleForm', () => {
  const channels: Channel[] = [{ id: 'c1', name: 'ops', type: 'webhook', url_host: 'h.io', has_secret: false, created_at: '', updated_at: '' }];
  const initial: AlertRule = {
    id: 'r1', owner_id: 'u', name: 'errors', query: 'rate({a="b"}[1m])', comparator: 'gt', threshold: 5, window: '5m',
    for_duration: '2m', cooldown: '0s', enabled: true, notify_channel_ids: ['c1'],
    services: [], level: '', level_and_above: false, match_text: '', exclude_text: '', send_logs: false, max_log_lines: 50,
    state: { state: 'ok', since: '', last_eval: null, last_value: 0, last_error: '' }, created_at: '', updated_at: '',
  };

  it('submits the edited rule', async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    render(withClient(<AlertRuleForm initial={initial} channels={channels} submitLabel="Save rule" onSubmit={onSubmit} onCancel={vi.fn()} />));
    fireEvent.change(screen.getByLabelText('Threshold'), { target: { value: '9.5' } });
    fireEvent.click(screen.getByLabelText('Comparator lte'));
    fireEvent.click(screen.getByLabelText('Channel ops')); // deselect
    fireEvent.click(screen.getByLabelText('Save rule'));
    await waitFor(() => expect(onSubmit).toHaveBeenCalled());
    expect(onSubmit).toHaveBeenCalledWith({
      name: 'errors', query: 'rate({a="b"}[1m])', comparator: 'lte', threshold: 9.5, window: '5m', for_duration: '2m',
      cooldown: '0s', enabled: true, notify_channel_ids: [],
    });
  });

  it('rejects bad input before calling the server', async () => {
    const onSubmit = vi.fn();
    render(withClient(<AlertRuleForm initial={initial} channels={channels} submitLabel="Save rule" onSubmit={onSubmit} onCancel={vi.fn()} />));
    fireEvent.change(screen.getByLabelText('Window'), { target: { value: 'soon' } });
    fireEvent.click(screen.getByLabelText('Save rule'));
    expect(await screen.findByRole('alert')).toBeTruthy();
    expect(onSubmit).not.toHaveBeenCalled();
  });
});

describe('rule input round trip', () => {
  const raw: AlertRule = {
    id: 'r1', owner_id: 'u', name: 'raw', query: 'rate({a="b"}[1m])', comparator: 'gt', threshold: 5, window: '5m',
    for_duration: '0s', cooldown: '0s', enabled: true, notify_channel_ids: [],
    services: [], level: '', level_and_above: false, match_text: '', exclude_text: '', send_logs: false, max_log_lines: 50,
    state: { state: 'ok', since: '', last_eval: null, last_value: 0, last_error: '' }, created_at: '', updated_at: '',
  };
  const simple: AlertRule = { ...raw, name: 'api', query: 'built', services: ['api'], level: 'error', level_and_above: true, send_logs: true, max_log_lines: 20 };

  it('keeps a raw rule raw when toggled', () => {
    expect(isSimpleRule(raw)).toBe(false);
    const body = ruleToInput(raw, { enabled: false });
    expect(body.query).toBe('rate({a="b"}[1m])');
    expect(body.enabled).toBe(false);
    expect(body).not.toHaveProperty('service');
  });

  it('keeps a simple rule simple when toggled, so its service and log lines survive', () => {
    expect(isSimpleRule(simple)).toBe(true);
    const body = ruleToInput(simple, { enabled: false });
    expect(body).toMatchObject({ services: ['api'], level: 'error', level_and_above: true, send_logs: true, max_log_lines: 20, enabled: false });
    expect(body).not.toHaveProperty('query');
  });
});

describe('AlertRuleForm simple mode', () => {
  const channels: Channel[] = [{ id: 'c1', name: 'ops', type: 'email', smtp_host: 's', from: 'f', has_secret: false, created_at: '', updated_at: '' }];

  beforeEach(() => {
    (useSession as unknown as Mock).mockImplementation((sel: (s: unknown) => unknown) => sel({ status: 'signedIn', user: { role: 'editor' } }));
    vi.spyOn(api, 'GET').mockResolvedValue({
      data: { label: 'service', data: [{ name: 'api' }, { name: 'billing' }] }, error: undefined, response: new Response(),
    } as never);
  });
  afterEach(() => vi.restoreAllMocks());

  it('starts in simple mode and lists services to pick from', async () => {
    render(withClient(<AlertRuleForm channels={channels} submitLabel="Create rule" onSubmit={vi.fn()} onCancel={vi.fn()} />));
    fireEvent.click(await screen.findByLabelText('Choose services'));
    expect(screen.getByLabelText('Service api')).toBeTruthy();
    expect(screen.getByLabelText('Service billing')).toBeTruthy();
    expect(screen.queryByLabelText('Example query')).toBeNull();
  });

  it('submits a structured rule with no query, and the server builds it', async () => {
    const onSubmit = vi.fn().mockResolvedValue(undefined);
    render(withClient(<AlertRuleForm channels={channels} submitLabel="Create rule" onSubmit={onSubmit} onCancel={vi.fn()} />));
    fireEvent.click(await screen.findByLabelText('Choose services'));
    fireEvent.click(screen.getByLabelText('Service api'));
    fireEvent.click(screen.getByLabelText('Service billing'));
    fireEvent.click(screen.getByLabelText('Level warning'));
    fireEvent.click(screen.getByLabelText('Level and above'));
    fireEvent.change(screen.getByLabelText('Threshold'), { target: { value: '3' } });
    fireEvent.click(screen.getByLabelText('Window 15m'));
    fireEvent.change(screen.getByLabelText('Include text'), { target: { value: 'timeout' } });
    fireEvent.click(screen.getByLabelText('Send log lines'));
    fireEvent.change(screen.getByLabelText('Max log lines'), { target: { value: '20' } });
    fireEvent.click(screen.getByLabelText('Channel ops'));
    fireEvent.click(screen.getByLabelText('Create rule'));
    await waitFor(() => expect(onSubmit).toHaveBeenCalled());
    expect(onSubmit).toHaveBeenCalledWith({
      name: 'api, billing warning and above', comparator: 'gte', threshold: 3, window: '15m', for_duration: '0s', cooldown: '0s',
      enabled: true, notify_channel_ids: ['c1'], services: ['api', 'billing'], level: 'warning', level_and_above: true,
      match_text: 'timeout', exclude_text: '', send_logs: true, max_log_lines: 20,
    });
  });

  it('needs a service, and a valid log line count', async () => {
    const onSubmit = vi.fn();
    render(withClient(<AlertRuleForm channels={channels} submitLabel="Create rule" onSubmit={onSubmit} onCancel={vi.fn()} />));
    await screen.findByLabelText('Choose services');
    fireEvent.click(screen.getByLabelText('Create rule'));
    expect((await screen.findByRole('alert')).textContent).toMatch(/service/i);

    fireEvent.click(screen.getByLabelText('Choose services'));
    fireEvent.click(screen.getByLabelText('Service api'));
    fireEvent.click(screen.getByLabelText('Send log lines'));
    fireEvent.change(screen.getByLabelText('Max log lines'), { target: { value: '9000' } });
    fireEvent.click(screen.getByLabelText('Create rule'));
    await waitFor(() => expect(screen.getByRole('alert').textContent).toMatch(/log lines/i));
    expect(onSubmit).not.toHaveBeenCalled();
  });

  it('reopens a saved simple rule in simple mode and can switch to a raw query', async () => {
    const saved: AlertRule = {
      id: 'r2', owner_id: 'u', name: 'api errors', query: 'built', comparator: 'gte', threshold: 5, window: '5m',
      for_duration: '0s', cooldown: '0s', enabled: true, notify_channel_ids: [],
      services: ['api'], level: 'error', level_and_above: false, match_text: '', exclude_text: '', send_logs: true, max_log_lines: 30,
      state: { state: 'ok', since: '', last_eval: null, last_value: 0, last_error: '' }, created_at: '', updated_at: '',
    };
    render(withClient(<AlertRuleForm initial={saved} channels={channels} submitLabel="Save rule" onSubmit={vi.fn()} onCancel={vi.fn()} />));
    fireEvent.click(await screen.findByLabelText('Choose services'));
    expect((screen.getByLabelText('Service api') as HTMLInputElement).checked).toBe(true);
    expect((screen.getByLabelText('Service billing') as HTMLInputElement).checked).toBe(false);
    expect(screen.getByLabelText('Max log lines')).toHaveProperty('value', '30');
    fireEvent.click(screen.getByLabelText('Advanced rule'));
    expect(screen.queryByLabelText('Level error')).toBeNull();
    expect(screen.queryByLabelText('Choose services')).toBeNull();
  });
});
