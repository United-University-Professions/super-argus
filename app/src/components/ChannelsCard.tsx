import { useState, type CSSProperties } from 'react';

import { errorMessage, type Channel, type ChannelInput } from '@/api/client';
import { useAlertMutations, useChannels } from '@/hooks/useAlerts';
import { useTheme } from '@/theme';

import { Button, Card, Chip, ErrorText } from './ui';

type ChannelType = ChannelInput['type'];

const CHANNEL_TYPES: { id: ChannelType; label: string }[] = [
  { id: 'webhook', label: 'Webhook' },
  { id: 'email', label: 'Email' },
  { id: 'sms', label: 'SMS' },
  { id: 'sendgrid', label: 'SendGrid' },
];

/** Comma-separated recipients -> a trimmed, non-empty list. */
function toList(s: string): string[] {
  return s.split(',').map((x) => x.trim()).filter(Boolean);
}

/** One line describing a channel, by type, for the list view. */
function summarize(c: Channel): string {
  switch (c.type) {
    case 'email':
      return `email · ${c.smtp_host ?? ''} → ${c.from ?? ''}`;
    case 'sms':
      return `sms · ${c.account_sid ?? ''} → ${c.from ?? ''}`;
    case 'sendgrid':
      return `sendgrid · ${c.account_sid ?? ''} → ${c.from ?? ''}`;
    default:
      return `webhook · ${c.url_host ?? ''}`;
  }
}

/** Admin-only management of notification channels (webhook, email, SMS, SendGrid). */
export function ChannelsCard() {
  const t = useTheme();
  const channels = useChannels();
  const { createChannel, updateChannel, deleteChannel, testChannel } = useAlertMutations();
  // The channel being edited, or null when the form adds a new one.
  const [editing, setEditing] = useState<Channel | null>(null);
  const [type, setType] = useState<ChannelType>('webhook');
  const [name, setName] = useState('');
  const [url, setUrl] = useState('');
  const [smtpHost, setSmtpHost] = useState('');
  const [smtpPort, setSmtpPort] = useState('');
  const [username, setUsername] = useState('');
  const [accountSid, setAccountSid] = useState('');
  const [from, setFrom] = useState('');
  const [fromName, setFromName] = useState('');
  const [to, setTo] = useState('');
  const [secret, setSecret] = useState('');
  const [clearSecret, setClearSecret] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [results, setResults] = useState<Record<string, string>>({});

  const reset = () => {
    setEditing(null); setType('webhook');
    setName(''); setUrl(''); setSmtpHost(''); setSmtpPort(''); setUsername('');
    setAccountSid(''); setFrom(''); setFromName(''); setTo(''); setSecret(''); setClearSecret(false);
  };

  /** Load a channel into the form. Anything the API does not return (URL, port, username,
   *  account SID, secret) starts blank, and blank means "keep what is stored". */
  const startEdit = (c: Channel) => {
    reset();
    setError(null);
    setEditing(c);
    setType(c.type);
    setName(c.name);
    setSmtpHost(c.smtp_host ?? '');
    setFrom(c.from ?? '');
    setFromName(c.from_name ?? '');
    setTo((c.to ?? []).join(', '));
  };

  const submit = () => {
    setError(null);
    if (!name.trim()) return setError('Name is required');
    // Creating needs every field. Editing only needs the ones the API cannot hand back.
    const creating = editing === null;
    // New secret, an explicit clear (""), or omitted to keep the stored one.
    const secretField: Pick<ChannelInput, 'secret'> = clearSecret ? { secret: '' } : secret ? { secret } : {};

    let body: ChannelInput;
    if (type === 'webhook') {
      if (creating && !url.trim()) return setError('URL is required');
      body = { name: name.trim(), type: 'webhook', ...(url.trim() ? { url: url.trim() } : {}), ...secretField };
    } else if (type === 'email') {
      const port = Number(smtpPort);
      if (!smtpHost.trim()) return setError('SMTP host is required');
      if ((creating || smtpPort.trim()) && (!Number.isInteger(port) || port < 1 || port > 65535)) return setError('SMTP port must be between 1 and 65535');
      if (!from.trim()) return setError('From address is required');
      const recipients = toList(to);
      if (recipients.length === 0) return setError('At least one recipient is required');
      body = {
        name: name.trim(), type: 'email', smtp_host: smtpHost.trim(), ...(smtpPort.trim() ? { smtp_port: port } : {}),
        ...(username.trim() ? { username: username.trim() } : {}), from: from.trim(), to: recipients, ...secretField,
      };
    } else if (type === 'sms') {
      if (creating && !accountSid.trim()) return setError('Account SID is required');
      if (!from.trim()) return setError('From number is required');
      const recipients = toList(to);
      if (recipients.length === 0) return setError('At least one recipient is required');
      body = {
        name: name.trim(), type: 'sms', ...(accountSid.trim() ? { account_sid: accountSid.trim() } : {}),
        from: from.trim(), to: recipients, ...secretField,
      };
    } else {
      if (creating && !accountSid.trim()) return setError('Account SID is required');
      if (!from.trim()) return setError('From address is required');
      const recipients = toList(to);
      if (recipients.length === 0) return setError('At least one recipient is required');
      body = {
        name: name.trim(), type: 'sendgrid', ...(accountSid.trim() ? { account_sid: accountSid.trim() } : {}),
        from: from.trim(), ...(fromName.trim() ? { from_name: fromName.trim() } : {}), to: recipients, ...secretField,
      };
    }

    const handlers = { onSuccess: reset, onError: (e: unknown) => setError(errorMessage(e, creating ? 'Could not add the channel' : 'Could not save the channel')) };
    if (editing) updateChannel.mutate({ id: editing.id, body }, handlers);
    else createChannel.mutate(body, handlers);
  };
  const test = (id: string) =>
    testChannel.mutate(id, {
      onSuccess: (r) => setResults((m) => ({ ...m, [id]: r.ok ? 'Delivered' : `Failed: ${r.error ?? 'unknown error'}` })),
      onError: (e) => setResults((m) => ({ ...m, [id]: errorMessage(e, 'Test failed') })),
    });

  const field: CSSProperties = {
    color: t.text, backgroundColor: t.surface, borderColor: t.border, borderWidth: 1, borderStyle: 'solid',
    borderRadius: 8, padding: '8px 10px', fontSize: 14, width: '100%',
  };
  const hint: CSSProperties = { color: t.textDim, fontSize: 12 };
  const keep = editing ? ' (leave blank to keep)' : '';
  const secretWhat = type === 'webhook' ? 'signing secret' : type === 'email' ? 'SMTP password' : type === 'sms' ? 'auth token' : 'Twilio auth token';
  return (
    <Card style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <span style={{ color: t.text, fontSize: 16, fontWeight: 700 }}>Notification channels</span>
      {channels.data?.length === 0 && <span style={{ color: t.textDim }}>No channels yet.</span>}
      {channels.data?.map((c) => (
        <div key={c.id} style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
          <span style={{ color: t.text, fontWeight: 600 }}>{c.name}</span>
          <span style={{ color: t.textDim, fontSize: 12 }}>
            {summarize(c)}
            {c.has_secret ? ' · signed' : ''}
          </span>
          <div style={{ display: 'flex', gap: 8 }}>
            <Chip label="Edit" accessibilityLabel={`Edit channel ${c.name}`} selected={editing?.id === c.id} onPress={() => startEdit(c)} />
            <Chip label="Send test" accessibilityLabel={`Test ${c.name}`} onPress={() => test(c.id)} />
            <Chip
              label="Delete"
              accessibilityLabel={`Delete channel ${c.name}`}
              onPress={() => {
                if (editing?.id === c.id) reset();
                deleteChannel.mutate(c.id, { onError: (e) => setError(errorMessage(e, 'Could not delete the channel')) });
              }}
            />
          </div>
          {results[c.id] && <span style={{ color: t.textDim, fontSize: 12 }}>{results[c.id]}</span>}
        </div>
      ))}

      <span style={{ color: t.text, fontWeight: 600 }}>{editing ? `Edit ${editing.name}` : 'Add a channel'}</span>
      {editing ? (
        <span style={hint}>The channel type cannot change. Blank fields keep their current value.</span>
      ) : (
        <div style={{ display: 'flex', gap: 6 }}>
          {CHANNEL_TYPES.map((ct) => (
            <Chip
              key={ct.id}
              label={ct.label}
              selected={type === ct.id}
              accessibilityLabel={`Channel type ${ct.label}`}
              onPress={() => setType(ct.id)}
            />
          ))}
        </div>
      )}
      <input aria-label="Channel name" placeholder="Name" value={name} onChange={(e) => setName(e.target.value)} style={field} />

      {type === 'webhook' && (
        <input
          aria-label="Webhook URL"
          placeholder={editing ? `Keep ${editing.url_host ?? 'current URL'}` : 'https://example.com/hook'}
          value={url}
          onChange={(e) => setUrl(e.target.value)}
          autoCapitalize="none"
          autoCorrect="off"
          style={field}
        />
      )}

      {type === 'email' && (
        <>
          <input aria-label="SMTP host" placeholder="smtp.example.com" value={smtpHost} onChange={(e) => setSmtpHost(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="SMTP port" placeholder={editing ? 'Port (keep current)' : '587'} value={smtpPort} onChange={(e) => setSmtpPort(e.target.value)} inputMode="numeric" style={field} />
          <input aria-label="SMTP username" placeholder={editing ? 'Username (keep current)' : 'Username (optional)'} value={username} onChange={(e) => setUsername(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="From address" placeholder="alerts@example.com" value={from} onChange={(e) => setFrom(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="Recipients" placeholder="oncall@example.com, lead@example.com" value={to} onChange={(e) => setTo(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
        </>
      )}

      {type === 'sms' && (
        <>
          <input aria-label="Twilio account SID" placeholder={editing ? `Account SID (keep ${editing.account_sid ?? 'current'})` : 'ACxxxxxxxxxxxxxxxx'} value={accountSid} onChange={(e) => setAccountSid(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="From number" placeholder="+15550000000" value={from} onChange={(e) => setFrom(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="Recipients" placeholder="+15551111111, +15552222222" value={to} onChange={(e) => setTo(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
        </>
      )}

      {type === 'sendgrid' && (
        <>
          <input aria-label="Twilio account SID" placeholder={editing ? `Account SID (keep ${editing.account_sid ?? 'current'})` : 'ACxxxxxxxxxxxxxxxx'} value={accountSid} onChange={(e) => setAccountSid(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="From name" placeholder="Sender name (optional)" value={fromName} onChange={(e) => setFromName(e.target.value)} style={field} />
          <input aria-label="From address" placeholder="alerts@example.com" value={from} onChange={(e) => setFrom(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
          <input aria-label="Recipients" placeholder="oncall@example.com, lead@example.com" value={to} onChange={(e) => setTo(e.target.value)} autoCapitalize="none" autoCorrect="off" style={field} />
        </>
      )}

      <input
        aria-label="Secret"
        placeholder={`${secretWhat[0].toUpperCase()}${secretWhat.slice(1)}${editing ? keep : ' (optional)'}`}
        value={secret}
        onChange={(e) => { setSecret(e.target.value); if (e.target.value) setClearSecret(false); }}
        autoCapitalize="none"
        type="password"
        disabled={clearSecret}
        style={field}
      />
      {editing?.has_secret && (
        <Chip
          label={clearSecret ? `Will remove the ${secretWhat}` : `Remove the ${secretWhat}`}
          accessibilityLabel="Clear secret"
          selected={clearSecret}
          onPress={() => { setClearSecret((v) => !v); setSecret(''); }}
        />
      )}
      {error && <ErrorText>{error}</ErrorText>}
      <div style={{ display: 'flex', gap: 8 }}>
        <Button
          title={editing ? 'Save channel' : 'Add channel'}
          onPress={submit}
          loading={createChannel.isPending || updateChannel.isPending}
          style={{ flex: 1 }}
        />
        {editing && <Button title="Cancel edit" variant="ghost" onPress={() => { reset(); setError(null); }} />}
      </div>
    </Card>
  );
}
