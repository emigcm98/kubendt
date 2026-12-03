import { speedText } from '../linkKinds';
import { iconOf } from '../nodeIcons';

// What the two tabs of the link panel share about an end of the link.

export const endIcon = (nodeData) => iconOf(nodeData).src;

export const endLabel = (nodeData) => nodeData?.label || nodeData?.name || '—';

// What there is to say of an end, from KubeNDT Meshnet's report: a link not
// up, a speed that is not its kind's, the daemon's error. One list with the
// bad ones marked, so the summary and the end's block never disagree.
export const endFaults = (reported, kindRate) => {
  const faults = [];
  if (!reported) return faults;
  if (reported.state && reported.state !== 'up') {
    faults.push({ key: 'link', text: reported.state });
  }
  if (kindRate && reported.state && reported.kindRate !== kindRate) {
    faults.push({
      key: 'speed',
      text: reported.kindRate ? speedText(reported.kindRate) : 'not applied',
      title: "What this end sends is not held to the speed of the link's kind yet",
      bad: true,
    });
  }
  if (reported.error) faults.push({ key: 'error', text: reported.error, bad: true });
  return faults;
};

// A shaping as one line, the way the Declared line words the link's own.
export const shapingText = (s) =>
  [
    s.delay && `delay ${s.delay}${s.jitter ? ` ±${s.jitter}` : ''}`,
    s.loss && `loss ${s.loss}`,
    s.loss_model === 'gemodel' && `bursty loss${s.gemodel?.p ? ` ${s.gemodel.p}` : ''}`,
    s.duplicate && `duplicate ${s.duplicate}`,
    s.corrupt && `corrupt ${s.corrupt}`,
    s.reorder && `reorder ${s.reorder}`,
    s.rate && `rate ${s.rate}`,
    s.slot && `slot ${s.slot.min_delay}`,
  ]
    .filter(Boolean)
    .join(', ') || s.qdisc;
