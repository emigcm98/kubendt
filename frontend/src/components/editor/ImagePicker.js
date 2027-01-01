import React, { useEffect, useMemo, useState } from 'react';
import { createPortal } from 'react-dom';
import { coverage, imageEntry, imageNote, imageRef, nameOf } from '../podpanel/images';
import { ReactComponent as BoxIcon } from '../../assets/images/icons/box.svg';
import { ReactComponent as CloseIcon } from '../../assets/images/icons/close.svg';
import { ReactComponent as ErrorIcon } from '../../assets/images/icons/error.svg';
import { ReactComponent as InfoIcon } from '../../assets/images/icons/info.svg';
import { ReactComponent as LoadingIcon } from '../../assets/images/icons/loading.svg';
import { ReactComponent as LockIcon } from '../../assets/images/icons/lock.svg';
import { ReactComponent as SuccessIcon } from '../../assets/images/icons/success.svg';
import { ReactComponent as WarningIcon } from '../../assets/images/icons/warning.svg';
import { driverNamed } from './draft';
import { driverLabel } from './names';
import { useLookup } from './useLookup';
import '../Dialog.css';
import './ImagePicker.css';

const HOSTS = {
  'docker.io': 'Docker Hub',
  'quay.io': 'Quay',
  'ghcr.io': 'GitHub',
  'gcr.io': 'Google',
  'mcr.microsoft.com': 'Microsoft',
  'public.ecr.aws': 'Amazon ECR',
};
const hostName = (host) => HOSTS[host] || host;

// Where an image comes from, as a person says it, private being the name of a
// registry of ours.
export const sourceOf = (image, images) => {
  if (!image) return { text: '' };
  const mine = images.find((i) => i.image === image)?.registry;
  if (mine) return { text: mine, private: true };
  const host = imageRef(image).name.split('/')[0];
  return { text: host === 'localhost' ? 'On the workers' : hostName(host) };
};

const lastPart = (image) => image.slice(image.lastIndexOf('/') + 1);

// The plain router, whose images do for any node that asks for none.
const plainOf = (drivers) => drivers.find((d) => d.isDefault && d.type === 'router');

// The drivers an image is of when it is not one for a node of this driver.
const othersOf = (image, driver, drivers) => {
  const own = imageEntry(image, drivers).drivers;
  const plain = !driver?.knownImages?.length && own.includes(plainOf(drivers)?.name);
  return plain || own.includes(driver?.name) ? [] : own;
};

// What is offered to a node of a driver: the images it was tried with, and the
// ones of the private registries that are no other driver's. One that names
// none, the plain host, starts with the plain router's.
export const offersFor = (driver, drivers, images) => {
  const start = driver?.knownImages?.length ? driver : plainOf(drivers);
  const there = images.filter((i) => i.state !== 'missing');
  const isMine = (i) => i.drivers.includes(driver?.name);
  const isNear = (i) =>
    i.drivers.length === 0 &&
    (i.tried.length === 0 || i.tried.some((t) => t.driver === driver?.name));
  return {
    own: [
      ...there.filter(isMine).map((i) => i.image),
      ...(start?.knownImages || []).filter((k) => !there.some((i) => i.image === k)),
    ],
    others: there.filter(isNear),
  };
};

const Row = ({ image, name, source, note, picked, onPick, onUse }) => (
  <button
    type="button"
    className="image-row"
    aria-pressed={picked}
    title={image}
    onClick={() => onPick(image)}
    onDoubleClick={() => onUse(image)}
  >
    <span className="image-row-name">{name}</span>
    {note && <span className="image-row-note">{note}</span>}
    <span className="image-row-from">
      {source.private && <LockIcon className="app-icon" aria-hidden="true" />}
      {source.text}
    </span>
  </button>
);

const Line = ({ icon: Icon, tone, children }) => (
  <p className={`image-line${tone ? ` image-line-${tone}` : ''}`}>
    <Icon className="app-icon" aria-hidden="true" />
    <span>{children}</span>
  </p>
);

const missingNote = (found, image, from) => {
  const who = found.registry ? `Your private registry ${found.registry}` : from;
  if (found.versions?.length)
    return `${who} has it, but not as ${imageRef(image).version.slice(1)}.`;
  return `${who} does not have it${found.registry ? '' : ', or it is private'}.`;
};

const named = (names) =>
  names.length < 2
    ? names.join('')
    : `${names.slice(0, -1).join(', ')} and ${names[names.length - 1]}`;

// Where an image built on site is, as far as the workers say. Each lists its
// largest images, so one that is not listed may still be there.
const OnWorkers = ({ found }) => {
  const { have = [], lack = [] } = found.workers || {};
  if (have.length === 0 && lack.length === 0) {
    return (
      <Line icon={InfoIcon}>
        Built on site and imported on each worker, so it cannot be looked up from here.
      </Line>
    );
  }
  if (lack.length === 0) {
    return (
      <Line icon={SuccessIcon} tone="ok">
        Built on site, and every worker has it.
      </Line>
    );
  }
  if (have.length > 0) {
    return (
      <Line icon={WarningIcon} tone="warn">
        {`Built on site, and only ${named(have)} ${have.length > 1 ? 'report' : 'reports'} having it. A pod placed on ${lack.join(' or ')} does not start.`}
      </Line>
    );
  }
  return (
    <Line icon={WarningIcon} tone="warn">
      {`Built on site, and no worker reports having it. ${
        found.built ? `Build it from ${found.built} and import it` : 'Import it'
      } on each worker, or push it to a private registry.`}
    </Line>
  );
};

// What is known of the image in the field, whether it is there first.
const Found = ({ text, found, driver, drivers, onVersion }) => {
  if (!text) return <Line icon={InfoIcon}>Pick one, or write any other.</Line>;
  if (!found) {
    return (
      <p className="image-line">
        <LoadingIcon className="app-icon dlg-spin" aria-hidden="true" />
        <span>Looking it up</span>
      </p>
    );
  }
  if (found.error) {
    return (
      <Line icon={ErrorIcon} tone="wrong">
        {found.error}
      </Line>
    );
  }
  const image = found.image || text;
  const from = hostName(found.host || '');
  const note = imageNote(image, driver, drivers);
  const others = othersOf(image, driver, drivers);
  return (
    <>
      <p className="image-found-name">{image}</p>
      {found.state === 'found' &&
        (found.registry ? (
          <Line icon={LockIcon} tone="ok">
            {`It is in your private registry ${found.registry}, and the lab gets what it needs to pull it.`}
          </Line>
        ) : (
          <Line icon={SuccessIcon} tone="ok">{`${from} has it.`}</Line>
        ))}
      {found.state === 'missing' && (
        <Line icon={ErrorIcon} tone="wrong">
          {missingNote(found, image, from)}
        </Line>
      )}
      {found.state === 'refused' && (
        <Line icon={LockIcon} tone="wrong">
          {`It is in the private registry ${found.registry}, which this namespace may not use. An admin gives access to it.`}
        </Line>
      )}
      {found.state === 'workers' && <OnWorkers found={found} />}
      {found.state === 'unknown' && (
        <Line icon={InfoIcon}>{`It could not be looked up: ${found.detail}.`}</Line>
      )}
      {(note || others.length > 0) && (
        <Line icon={WarningIcon} tone="warn">
          {note || `It is an image of ${others.join(', ')}.`}
        </Line>
      )}
      {found.terms && <Line icon={InfoIcon}>{found.terms}</Line>}
      {found.versions?.length > 0 && (
        <div className="image-versions">
          <span>
            {found.state === 'missing'
              ? 'Its newest versions:'
              : 'With no version it runs latest, which changes. Its newest:'}
          </span>
          {found.versions.slice(0, 12).map((v) => (
            <button key={v} type="button" onClick={() => onVersion(`${nameOf(image)}:${v}`)}>
              {v}
            </button>
          ))}
        </div>
      )}
      {found.page && (
        <a className="image-page" href={found.page} target="_blank" rel="noopener noreferrer">
          {`See it on ${from}`}
        </a>
      )}
    </>
  );
};

// Where the image of a node is chosen: the ones its driver was tried with, the
// ones of the private registries, or any other written or pasted, which is
// looked up. One of another driver may bring that driver along.
const ImagePicker = ({ node, driver, drivers, images, namespace, onPick, onClose }) => {
  const [text, setText] = useState(node.image || '');
  const written = text.trim();
  const found = useLookup(namespace, written);
  const { own, others } = useMemo(
    () => offersFor(driver, drivers, images),
    [driver, drivers, images]
  );

  useEffect(() => {
    // Before the editor, where Esc lets go of the node.
    const onKey = (e) => {
      if (e.key !== 'Escape') return;
      e.stopPropagation();
      onClose();
    };
    window.addEventListener('keydown', onKey, true);
    return () => window.removeEventListener('keydown', onKey, true);
  }, [onClose]);

  // One picked shows the list as it was, what is typed narrows it.
  const whole = !written || own.includes(written) || others.some((i) => i.image === written);
  const typed = whole || written === node.image ? '' : written.toLowerCase();
  const matching = (image) => image.toLowerCase().includes(typed);
  const image = found?.image || written;
  const isPage = written.includes('://') || /\s/.test(written);
  const usable = !!written && !found?.error && (!isPage || !!found?.image);
  const other = driverNamed(drivers, othersOf(image, driver, drivers)[0]);
  const gone = ['missing', 'refused'].includes(found?.state);
  const use = (chosen, brings) => {
    if (chosen !== node.image || brings) onPick(chosen, brings);
    onClose();
  };
  const row = (name, note) => ({
    image: name,
    picked: name === written,
    note,
    source: sourceOf(name, images),
    onPick: setText,
    onUse: use,
  });
  const shownOwn = own.filter(matching);
  const shownOthers = others.filter((i) => matching(i.image));

  return createPortal(
    <div className="dlg-overlay" onClick={onClose}>
      <form
        className="dlg dlg-mid image-picker"
        role="dialog"
        aria-label={`Image of ${node.name}`}
        onClick={(e) => e.stopPropagation()}
        onSubmit={(e) => {
          e.preventDefault();
          if (usable) use(image, other?.name);
        }}
      >
        <div className="dlg-head">
          <BoxIcon className="app-icon" aria-hidden="true" />
          <h2 className="dlg-title">{`Image of ${node.name}`}</h2>
          <button type="button" className="dlg-close" onClick={onClose} title="Close">
            <CloseIcon className="app-icon" />
          </button>
        </div>
        <div className="dlg-body">
          <input
            className="dlg-input"
            aria-label="Image"
            value={text}
            placeholder="quay.io/frrouting/frr:10.7.1, or the address of its page"
            spellCheck={false}
            autoComplete="off"
            autoFocus
            aria-invalid={found?.error ? 'true' : undefined}
            onFocus={(e) => e.target.select()}
            onChange={(e) => setText(e.target.value)}
          />
          <div className="image-found" role="status">
            <Found
              text={written}
              found={found}
              driver={driver}
              drivers={drivers}
              onVersion={setText}
            />
          </div>
          {shownOwn.length > 0 && (
            <>
              <h3 className="dlg-label">
                {driver?.knownImages?.length
                  ? `Tried with ${driverLabel(driver.name)}`
                  : 'To start with, any other works too'}
              </h3>
              {shownOwn.map((i) => (
                <Row key={i} name={sourceOf(i, images).private ? lastPart(i) : i} {...row(i)} />
              ))}
            </>
          )}
          {shownOthers.length > 0 && (
            <>
              <h3 className="dlg-label">Also in your private registries</h3>
              {shownOthers.map((i) => (
                <Row
                  key={i.image}
                  name={lastPart(i.image)}
                  {...row(i.image, driver?.knownImages?.length ? coverage(i).text : '')}
                />
              ))}
            </>
          )}
        </div>
        <div className="dlg-foot">
          <button type="button" className="dlg-btn dlg-btn-quiet" onClick={onClose}>
            Cancel
          </button>
          {other && (
            <button
              type="button"
              className="dlg-btn dlg-btn-quiet"
              disabled={!usable}
              onClick={() => use(image)}
            >
              {`Use it and stay on ${driver ? driver.name : 'this driver'}`}
            </button>
          )}
          <button type="submit" className="dlg-btn dlg-btn-primary" disabled={!usable}>
            {other ? `Use it with ${other.name}` : gone ? 'Use it anyway' : 'Use it'}
          </button>
        </div>
      </form>
    </div>,
    document.body
  );
};

export default ImagePicker;
