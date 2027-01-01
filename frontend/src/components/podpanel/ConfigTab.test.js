import { fireEvent, render, screen } from '@testing-library/react';
import ConfigTab from './ConfigTab';

const caps = [{ id: 'L3Capable', label: 'Level 3', methods: [{ name: 'set_ip' }] }];
const history = [
  { id: 1, action_type: 'set_ip', action: { type: 'set_ip' }, executed_at: 'x' },
  { id: 2, action_type: 'custom', action: { type: 'custom' }, executed_at: 'x' },
];
const tab = (props = {}) => {
  const [onEdit, onShowEntry] = [jest.fn(), jest.fn()];
  const view = render(
    <ConfigTab
      driverDisplay="FRR"
      driverName="FRRRouterDriver"
      driverCaps={caps}
      driverHistory={history}
      onReloadHistory={() => {}}
      onEdit={onEdit}
      onShowEntry={onShowEntry}
      formatHistoryDate={(d) => d}
      {...props}
    />
  );
  return { onEdit, onShowEntry, ...view };
};

test('it reads what is applied, by capability, and deletes nothing', () => {
  const { container, onShowEntry } = tab();
  expect([...container.querySelectorAll('.config-group-label')].map((e) => e.textContent)).toEqual([
    'L3Capable',
    'Other',
  ]);
  fireEvent.click(screen.getAllByTitle('Show action details')[1]);
  expect(onShowEntry).toHaveBeenCalledWith(history[1]);
  const titles = [...container.querySelectorAll('button')].map((b) => b.title + b.textContent);
  expect(titles.join(' ')).not.toMatch(/delete|clear/i);
});

test('what is applied is taken away in Edit, where it sends', () => {
  const { onEdit, unmount } = tab();
  fireEvent.click(screen.getByText('Take away in Edit'));
  expect(onEdit).toHaveBeenCalledTimes(1);
  unmount();
  // Not while a window is open, nor with nothing applied, nor for who cannot edit.
  const held = tab({ editNote: 'Close the open windows to edit the lab' });
  expect(screen.getByText('Take away in Edit')).toBeDisabled();
  expect(screen.getByText('Take away in Edit').title).toBe(
    'Close the open windows to edit the lab'
  );
  held.unmount();
  const none = tab({ driverHistory: [] });
  expect(screen.queryByText('Take away in Edit')).toBeNull();
  expect(screen.getByText('No operations applied')).toBeInTheDocument();
  none.unmount();
  tab({ onEdit: null });
  expect(screen.queryByText('Take away in Edit')).toBeNull();
});
