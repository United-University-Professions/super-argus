import { useState, type CSSProperties } from 'react';

import { errorMessage, type AlertRule, type AlertRuleInput, type Channel } from '@/api/client';
import { useServices } from '@/hooks/useLogs';
import {
  COMPARATORS,
  DEFAULT_MAX_LOG_LINES,
  MAX_LOG_LINES,
  RULE_LEVELS,
  SEVERITIES,
  WINDOW_CHOICES,
  describeLevel,
  isSimpleRule,
  validDuration,
} from '@/lib/alerts';
import { mono, useTheme } from '@/theme';

import { QueryInput } from './QueryInput';
import { Button, Chip, ErrorText } from './ui';

const EXAMPLE = 'sum(count_over_time({service="api"} |= "error" [5m]))';

type Mode = 'simple' | 'advanced';

/**
 * Create or edit an alert rule. A simple rule picks a service, a level, a count and a
 * window; the server builds the query. Advanced takes a hand-written metric query.
 * The server re-validates everything.
 */
export function AlertRuleForm({
  initial,
  channels,
  submitLabel,
  onSubmit,
  onCancel,
}: {
  initial?: AlertRule;
  channels: Channel[];
  submitLabel: string;
  onSubmit: (body: AlertRuleInput) => Promise<unknown>;
  onCancel: () => void;
}) {
  const t = useTheme();
  const services = useServices();
  // Existing raw-query rules open in Advanced; everything else starts Simple.
  const [mode, setMode] = useState<Mode>(initial && !isSimpleRule(initial) ? 'advanced' : 'simple');
  const [name, setName] = useState(initial?.name ?? '');
  const [query, setQuery] = useState(initial?.query ?? '');
  const [service, setService] = useState(initial?.service ?? '');
  const [level, setLevel] = useState<string>(initial?.level ?? 'error');
  const [andAbove, setAndAbove] = useState(initial?.level_and_above ?? false);
  const [matchText, setMatchText] = useState(initial?.match_text ?? '');
  const [excludeText, setExcludeText] = useState(initial?.exclude_text ?? '');
  const [sendLogs, setSendLogs] = useState(initial?.send_logs ?? false);
  const [maxLines, setMaxLines] = useState(String(initial?.max_log_lines ?? DEFAULT_MAX_LOG_LINES));
  const [comparator, setComparator] = useState<AlertRule['comparator']>(initial?.comparator ?? (initial ? 'gt' : 'gte'));
  const [threshold, setThreshold] = useState(String(initial?.threshold ?? 5));
  const [windowText, setWindowText] = useState(initial?.window ?? '5m');
  const [forText, setForText] = useState(initial?.for_duration ?? '0s');
  const [cooldown, setCooldown] = useState(initial?.cooldown ?? '0s');
  const [severity, setSeverity] = useState<AlertRule['severity']>(initial?.severity ?? 'warning');
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const [picked, setPicked] = useState<string[]>(initial?.notify_channel_ids ?? []);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const simple = mode === 'simple';
  // The service list is only what has logged recently; keep the rule's own service pickable.
  const serviceNames = [...new Set([...(services.data ?? []).map((s) => s.name), ...(service ? [service] : [])])];

  const save = async () => {
    const th = Number(threshold);
    if (simple && !service.trim()) return setError('Pick a service');
    if (!simple && !query.trim()) return setError('Enter a metric query');
    if (threshold.trim() === '' || !Number.isFinite(th)) return setError(simple ? 'Count must be a number' : 'Threshold must be a number');
    if (!validDuration(windowText, false)) return setError('Window must be a duration such as 5m');
    if (!validDuration(forText, true)) return setError('"For" must be a duration such as 2m, or 0s');
    if (!validDuration(cooldown, true)) return setError('Cooldown must be a duration such as 30m, or 0s');
    const lines = Number(maxLines);
    if (simple && sendLogs && (!Number.isInteger(lines) || lines < 1 || lines > MAX_LOG_LINES)) {
      return setError(`Log lines must be a whole number from 1 to ${MAX_LOG_LINES}`);
    }
    const ruleName = name.trim() || (simple ? `${service} ${describeLevel(level, andAbove)}` : '');
    if (!ruleName) return setError('Give the rule a name');

    const common = {
      name: ruleName,
      comparator,
      threshold: th,
      window: windowText.trim(),
      for_duration: forText.trim() || '0s',
      cooldown: cooldown.trim() || '0s',
      severity,
      enabled,
      notify_channel_ids: picked,
    };
    const body: AlertRuleInput = simple
      ? {
          ...common,
          service: service.trim(),
          level: level as AlertRuleInput['level'],
          level_and_above: andAbove && level !== '' && level !== 'fatal',
          match_text: matchText.trim(),
          exclude_text: excludeText.trim(),
          send_logs: sendLogs,
          max_log_lines: sendLogs ? lines : DEFAULT_MAX_LOG_LINES,
        }
      : { ...common, query: query.trim() };
    setBusy(true);
    setError(null);
    try {
      await onSubmit(body);
    } catch (e) {
      setError(errorMessage(e, 'Could not save the rule'));
    } finally {
      setBusy(false);
    }
  };

  const field: CSSProperties = {
    color: t.text, backgroundColor: t.surface, borderColor: t.border, borderWidth: 1, borderStyle: 'solid',
    borderRadius: 8, padding: '8px 10px', fontSize: 14,
  };
  const label: CSSProperties = { color: t.textDim, fontSize: 12 };
  const row: CSSProperties = { display: 'flex', flexWrap: 'wrap', gap: 6, alignItems: 'center' };
  const toggle = (id: string) => setPicked((p) => (p.includes(id) ? p.filter((x) => x !== id) : [...p, id]));

  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10, padding: 12, backgroundColor: t.surfaceAlt, borderRadius: 10, borderWidth: 1, borderStyle: 'solid', borderColor: t.border }}>
      <div style={row}>
        <Chip label="Simple" accessibilityLabel="Simple rule" selected={simple} onPress={() => setMode('simple')} />
        <Chip label="Advanced query" accessibilityLabel="Advanced rule" selected={!simple} onPress={() => setMode('advanced')} />
      </div>
      <input
        aria-label="Rule name"
        placeholder={simple ? 'Rule name (optional)' : 'Rule name'}
        value={name}
        onChange={(e) => setName(e.target.value)}
        style={{ ...field, width: '100%' }}
      />

      {simple ? (
        <>
          <span style={label}>Service</span>
          {serviceNames.length > 0 ? (
            <div style={row}>
              {serviceNames.map((s) => (
                <Chip key={s} label={s} accessibilityLabel={`Service ${s}`} selected={service === s} onPress={() => setService(s)} />
              ))}
            </div>
          ) : (
            <input aria-label="Service name" placeholder="Service name" value={service} onChange={(e) => setService(e.target.value)} autoCapitalize="none" style={{ ...field, width: '100%' }} />
          )}
          <span style={label}>Log level</span>
          <div style={row}>
            <Chip label="Any" accessibilityLabel="Level any" selected={level === ''} onPress={() => setLevel('')} />
            {RULE_LEVELS.map((l) => (
              <Chip key={l} label={l} accessibilityLabel={`Level ${l}`} selected={level === l} onPress={() => setLevel(l)} />
            ))}
            {level !== '' && level !== 'fatal' && (
              <Chip label="and above" accessibilityLabel="Level and above" selected={andAbove} onPress={() => setAndAbove((v) => !v)} />
            )}
          </div>
          <span style={label}>Alert when the number of matching lines is</span>
        </>
      ) : (
        <>
          <QueryInput value={query} onChange={setQuery} onSubmit={() => void save()} />
          {!query && (
            <span style={{ ...mono, color: t.textDim, fontSize: 11 }} aria-label="Example query">
              e.g. {EXAMPLE}
            </span>
          )}
          <span style={label}>Fire when the query value is</span>
        </>
      )}
      <div style={row}>
        {COMPARATORS.map((c) => (
          <Chip key={c.id} label={c.symbol} accessibilityLabel={`Comparator ${c.id}`} selected={comparator === c.id} onPress={() => setComparator(c.id)} />
        ))}
        <input
          aria-label="Threshold"
          placeholder={simple ? 'Count' : 'Threshold'}
          value={threshold}
          onChange={(e) => setThreshold(e.target.value)}
          inputMode="decimal"
          style={{ ...field, minWidth: 100 }}
        />
      </div>

      {simple && (
        <>
          <span style={label}>Within</span>
          <div style={row}>
            {WINDOW_CHOICES.map((w) => (
              <Chip key={w} label={w} accessibilityLabel={`Window ${w}`} selected={windowText === w} onPress={() => setWindowText(w)} />
            ))}
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={label}>Only lines containing (optional)</span>
              <input aria-label="Include text" value={matchText} onChange={(e) => setMatchText(e.target.value)} autoCapitalize="none" style={{ ...field, width: '100%' }} />
            </div>
            <div style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 4 }}>
              <span style={label}>Ignore lines containing (optional)</span>
              <input aria-label="Exclude text" value={excludeText} onChange={(e) => setExcludeText(e.target.value)} autoCapitalize="none" style={{ ...field, width: '100%' }} />
            </div>
          </div>
          <span style={label}>The alert always includes the time, service and level.</span>
          <div style={row}>
            <Chip
              label={sendLogs ? 'Sending log lines' : 'Send log lines'}
              accessibilityLabel="Send log lines"
              selected={sendLogs}
              onPress={() => setSendLogs((v) => !v)}
            />
            {sendLogs && (
              <>
                <span style={label}>up to</span>
                <input
                  aria-label="Max log lines"
                  value={maxLines}
                  onChange={(e) => setMaxLines(e.target.value)}
                  inputMode="numeric"
                  style={{ ...field, width: 80 }}
                />
                <span style={label}>of the lines that triggered it (email and webhook)</span>
              </>
            )}
          </div>
        </>
      )}

      <div style={{ display: 'flex', gap: 8 }}>
        {[
          { l: 'Window', v: windowText, set: setWindowText },
          { l: 'For', v: forText, set: setForText },
          { l: 'Cooldown', v: cooldown, set: setCooldown },
        ].map((f) => (
          <div key={f.l} style={{ flex: 1, display: 'flex', flexDirection: 'column', gap: 4 }}>
            <span style={label}>{f.l}</span>
            <input aria-label={f.l} value={f.v} onChange={(e) => f.set(e.target.value)} autoCapitalize="none" style={{ ...field, width: '100%' }} />
          </div>
        ))}
      </div>
      <span style={label}>Severity</span>
      <div style={row}>
        {SEVERITIES.map((s) => (
          <Chip key={s} label={s} accessibilityLabel={`Severity ${s}`} selected={severity === s} onPress={() => setSeverity(s)} />
        ))}
      </div>
      <span style={label}>Notify</span>
      {channels.length === 0 ? (
        <span style={{ color: t.textDim, fontSize: 12 }}>No channels yet. An admin can add one in Settings.</span>
      ) : (
        <div style={row}>
          {channels.map((c) => (
            <Chip key={c.id} label={c.name} accessibilityLabel={`Channel ${c.name}`} selected={picked.includes(c.id)} onPress={() => toggle(c.id)} />
          ))}
        </div>
      )}
      <Chip label={enabled ? 'Enabled' : 'Disabled'} accessibilityLabel="Enabled" selected={enabled} onPress={() => setEnabled((e) => !e)} />
      {error && <ErrorText>{error}</ErrorText>}
      <div style={{ display: 'flex', gap: 8 }}>
        <Button title={submitLabel} onPress={() => void save()} loading={busy} style={{ flex: 1 }} />
        <Button title="Cancel" variant="ghost" onPress={onCancel} />
      </div>
    </div>
  );
}
