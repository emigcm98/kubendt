import React, { useEffect, useMemo, useRef, useState } from 'react';
import { API_BASE_URL } from '../config';
import { markHits } from '../components/PodLogsModal';
import { ReactComponent as DownloadIcon } from '../assets/images/icons/download.svg';
import { ReactComponent as CopyIcon } from '../assets/images/icons/copy.svg';
import '../components/ToolWindow.css';
import '../components/PodLogsModal.css';
import './BackendLogs.css';
import { copyToClipboard } from '../components/clipboard';

const LEVELS = ['debug', 'info', 'warn', 'error'];
const SHOW = [
  ['debug', 'All levels'],
  ['info', 'Info and above'],
  ['warn', 'Warnings and errors'],
  ['error', 'Errors'],
];
const POLL_MS = 2000;
const MAX_LINES = 5000;
const LEVEL_KEY = 'KUBENDT_LOG_LEVEL';

const two = (n) => String(n).padStart(2, '0');
const clock = (d) => `${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())}`;
const day = (d) => `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
const asText = (e) =>
  e.gap
    ? `--- ${e.message} ---`
    : `${day(e.at)} ${clock(e.at)} ${e.level.toUpperCase().padEnd(5)} ${e.message}`;

// The backend's own log, read from its memory and followed while the tab is
// open. It starts at the backend's last start: nothing is kept across one.
const BackendLogs = ({ canSetLevel }) => {
  const bodyRef = useRef(null);
  // The backend being read and its last line here, so a poll asks for the rest.
  const cursor = useRef({ instance: '', last: 0 });
  const [lines, setLines] = useState([]);
  const [info, setInfo] = useState(null);
  const [error, setError] = useState('');
  const [filter, setFilter] = useState('');
  const [show, setShow] = useState('debug');
  const [follow, setFollow] = useState(true);
  const [savingLevel, setSavingLevel] = useState(false);
  const [levelError, setLevelError] = useState('');

  useEffect(() => {
    let live = true;
    const read = async () => {
      try {
        let res = await fetch(`${API_BASE_URL}/backend/logs?after=${cursor.current.last}`);
        if (!res.ok) throw new Error(`HTTP ${res.status}`);
        let doc = await res.json();
        const restarted = cursor.current.instance && doc.instance !== cursor.current.instance;
        if (restarted) {
          // Another backend's memory: its lines are numbered from 1 again.
          res = await fetch(`${API_BASE_URL}/backend/logs`);
          if (!res.ok) throw new Error(`HTTP ${res.status}`);
          doc = await res.json();
        }
        if (!live) return;
        const fresh = (doc.entries || []).map((e) => ({
          ...e,
          at: new Date(e.time),
          key: `${doc.instance}-${e.seq}`,
        }));
        const marks = [];
        if (restarted) {
          marks.push({ gap: true, key: `r-${doc.instance}`, message: 'the backend restarted' });
        } else if (
          cursor.current.last > 0 &&
          fresh.length &&
          fresh[0].seq > cursor.current.last + 1
        ) {
          const lost = fresh[0].seq - cursor.current.last - 1;
          marks.push({
            gap: true,
            key: `g-${doc.instance}-${fresh[0].seq}`,
            message: `${lost} line(s) not kept`,
          });
        }
        cursor.current = { instance: doc.instance, last: doc.last };
        setInfo({ level: doc.level, started: new Date(doc.started), capacity: doc.capacity });
        setError('');
        if (marks.length || fresh.length) {
          setLines((prev) => [...prev, ...marks, ...fresh].slice(-MAX_LINES));
        }
      } catch (err) {
        if (live) setError(err.message);
      }
    };
    // One read at a time: the next waits for this one's answer, or a slow
    // one would be asked twice from the same line and show its lines twice.
    let timer;
    const loop = async () => {
      await read();
      if (live) timer = setTimeout(loop, POLL_MS);
    };
    loop();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, []);

  const needle = filter.trim().toLowerCase();
  const visible = useMemo(() => {
    const from = LEVELS.indexOf(show);
    return lines.filter(
      (e) =>
        e.gap ||
        (LEVELS.indexOf(e.level) >= from && (!needle || e.message.toLowerCase().includes(needle)))
    );
  }, [lines, show, needle]);
  const shownCount = visible.filter((e) => !e.gap).length;
  const total = lines.filter((e) => !e.gap).length;

  useEffect(() => {
    if (follow && bodyRef.current) bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
  }, [visible, follow]);

  // Scrolling up to read stops the following, the end takes it up again.
  const onScroll = () => {
    const el = bodyRef.current;
    if (!el) return;
    const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
    if (atEnd !== follow) setFollow(atEnd);
  };

  const text = () => visible.map(asText).join('\n');
  const copy = () => copyToClipboard(text());
  const download = () => {
    const a = document.createElement('a');
    a.href = URL.createObjectURL(new Blob([text() + '\n'], { type: 'text/plain' }));
    a.download = `kubendt-backend-${day(new Date())}.log`;
    a.click();
    URL.revokeObjectURL(a.href);
  };

  const setLevel = async (level) => {
    setSavingLevel(true);
    setLevelError('');
    try {
      const res = await fetch(`${API_BASE_URL}/settings`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ values: { [LEVEL_KEY]: level } }),
      });
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        throw new Error(data?.error || `HTTP ${res.status}`);
      }
      setInfo((prev) => (prev ? { ...prev, level } : prev));
    } catch (err) {
      setLevelError(err.message);
    } finally {
      setSavingLevel(false);
    }
  };

  return (
    <section className="cl-card bl-card">
      <div className="cl-card-head">
        <h2 className="cl-card-title">Backend log</h2>
        {info && (
          <span
            className="bl-since"
            title="The log is kept in memory and starts again with the backend"
          >
            since {day(info.started)} {clock(info.started)}
          </span>
        )}
        <span className="cl-space" />
        {info && (
          <label
            className="bl-level"
            title={`What the backend logs, for everyone (${LEVEL_KEY}). Nothing below it is kept.`}
          >
            Logging from
            {canSetLevel ? (
              <select
                className="tw-input"
                value={info.level}
                disabled={savingLevel}
                onChange={(e) => setLevel(e.target.value)}
              >
                {LEVELS.map((l) => (
                  <option key={l} value={l}>
                    {l}
                  </option>
                ))}
              </select>
            ) : (
              <strong>{info.level}</strong>
            )}
          </label>
        )}
      </div>
      {(error || levelError) && (
        <div className="bl-alert" role="alert">
          {error ? `Could not read the log: ${error}` : `Could not set the level: ${levelError}`}
        </div>
      )}
      <div className="tw-bar bl-bar">
        <input
          type="search"
          className="tw-input logs-filter"
          placeholder="Search the lines, a namespace or a pod"
          value={filter}
          onChange={(e) => setFilter(e.target.value)}
        />
        <select
          className="tw-input"
          value={show}
          onChange={(e) => setShow(e.target.value)}
          title="Which of the lines logged this view shows"
          aria-label="Levels shown"
        >
          {SHOW.map(([value, label]) => (
            <option key={value} value={value}>
              {label}
            </option>
          ))}
        </select>
        <label className="tw-check" title="Scroll with new lines">
          <input
            type="checkbox"
            checked={follow}
            onChange={(e) => {
              setFollow(e.target.checked);
              if (e.target.checked && bodyRef.current) {
                bodyRef.current.scrollTop = bodyRef.current.scrollHeight;
              }
            }}
          />
          Follow
        </label>
        <span className="logs-count">
          {shownCount === total ? `${total} lines` : `${shownCount} of ${total}`}
        </span>
        <button
          type="button"
          className="tw-icon-btn logs-act"
          title="Copy the visible lines"
          onClick={copy}
        >
          <CopyIcon className="app-icon" aria-hidden="true" />
        </button>
        <button
          type="button"
          className="tw-icon-btn logs-act"
          title="Download the visible lines"
          onClick={download}
        >
          <DownloadIcon className="app-icon" aria-hidden="true" />
        </button>
      </div>
      <div ref={bodyRef} className="logs-body tw-console bl-body" onScroll={onScroll}>
        {shownCount === 0 ? (
          <div className="logs-empty">
            {!info && !error ? 'Reading…' : total === 0 ? 'Nothing logged yet' : 'No line matches'}
          </div>
        ) : (
          visible.map((e) =>
            e.gap ? (
              <div key={e.key} className="bl-gap">
                {e.message}
              </div>
            ) : (
              <div key={e.key} className={`bl-line bl-${e.level}`}>
                <span className="bl-time" title={e.at.toLocaleString()}>
                  {clock(e.at)}
                </span>
                <span className="bl-lvl">{e.level}</span>
                <span className="bl-msg">{needle ? markHits(e.message, needle) : e.message}</span>
              </div>
            )
          )
        )}
      </div>
    </section>
  );
};

export default BackendLogs;
