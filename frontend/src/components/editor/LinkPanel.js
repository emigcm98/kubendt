import React, { useEffect, useState } from 'react';
import LinkFields from '../LinkFields';
import { SHAPING_FIELDS, formOfLink, linkProblems, linkSpec } from '../linkForm';
import { iconOf } from '../nodeIcons';
import { ReactComponent as LinkIcon } from '../../assets/images/icons/link.svg';
import { ReactComponent as TrashIcon } from '../../assets/images/icons/trash.svg';
import SidePanel, { TO_APPLY, useStanding } from './SidePanel';
import { driverOf, externalNamed, labelOf, nodeOfPod, typeOf, usedOn } from './draft';

const endOf = (draft, drivers, link, pod) => {
  const external = externalNamed(draft, pod);
  if (external) {
    return {
      pod,
      label: pod,
      icon: iconOf({ type: 'external' }).src,
      used: new Set(),
      external: external.intf
        ? `Through ${external.intf} of the worker.`
        : 'Pick it on the graph to name the interface of the worker.',
    };
  }
  const node = nodeOfPod(draft, pod);
  return {
    pod,
    label: node ? labelOf({ name: pod, node }) : pod,
    icon: iconOf({ type: typeOf(drivers, node), icon: node?.icon }).src,
    used: usedOn(draft, pod, link.key),
    naming: driverOf(drivers, node)?.interfaceNameConstraints,
  };
};

// Every field of a link's form, the ones left empty to take them off it.
const patchOf = (form, ends) => {
  const [a, b] = ends.map((e, i) => ({ pod: e.pod, ...form.ends[i] }));
  const { node, peerNode, localIntf, peerIntf, ...rest } = linkSpec(a, b, {
    ...form,
    name: form.name.trim(),
  });
  return {
    ...Object.fromEntries(['kind', 'name', ...SHAPING_FIELDS.map(([f]) => f)].map((f) => [f, ''])),
    ...rest,
    ...(ends[0].external ? {} : { localIntf }),
    ...(ends[1].external ? {} : { peerIntf }),
  };
};

const Pending = ({ pending }) => {
  useStanding(pending ? TO_APPLY : '');
  return null;
};

// The link picked on the graph. It is written when a field is left, problems
// included, which the check then names too.
const LinkPanel = ({ draft, link, catalogue, onUpdate, onDelete }) => {
  const { drivers, kinds, kindsTaken } = catalogue;
  const [form, setForm] = useState(() => formOfLink(link));
  useEffect(() => setForm(formOfLink(link)), [link]);
  const ends = [link.node, link.peerNode].map((pod) => endOf(draft, drivers, link, pod));
  const outside = ends.some((e) => e.external);
  const saved = formOfLink(link);
  const same = JSON.stringify(form) === JSON.stringify(saved);
  const commit = (next) => onUpdate(patchOf(next, ends));

  return (
    <SidePanel
      icon={<LinkIcon className="app-icon" aria-hidden="true" />}
      title={link.name || 'Link'}
      actions={
        <button
          type="button"
          className="editor-icon-btn editor-icon-danger"
          title="Delete the link (Del)"
          onClick={onDelete}
        >
          <TrashIcon className="app-icon" aria-hidden="true" />
        </button>
      }
    >
      <form
        onSubmit={(e) => {
          e.preventDefault();
          if (!same) commit(form);
        }}
        onBlur={() => !same && commit(form)}
        onKeyDown={(e) => e.key === 'Escape' && setForm(saved)}
      >
        <Pending pending={!same} />
        <LinkFields
          ends={ends}
          form={form}
          problems={linkProblems(form, ends)}
          // A link to the external network takes no kind.
          kinds={kindsTaken && !outside ? kinds : null}
          onChange={(next) => {
            setForm(next);
            // A pick is whole as it is, a text is when it is left.
            if (next.kind !== form.kind) commit(next);
          }}
        />
        <button type="submit" hidden aria-hidden="true" tabIndex={-1} />
      </form>
    </SidePanel>
  );
};

export default LinkPanel;
