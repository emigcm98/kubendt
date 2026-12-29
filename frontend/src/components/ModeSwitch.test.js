import { fireEvent, render, screen } from '@testing-library/react';
import ModeSwitch from './ModeSwitch';

const half = (name) => screen.getByRole('button', { name: new RegExp(`^${name}`) });

describe('the switch between the two modes', () => {
  test('says which one is on and takes to the other', () => {
    const onSwitch = jest.fn();
    render(<ModeSwitch mode="operate" title="Edit the lab" onSwitch={onSwitch} />);
    expect(half('Operate')).toHaveAttribute('aria-pressed', 'true');
    expect(half('Edit')).toHaveAttribute('aria-pressed', 'false');
    expect(half('Edit')).toHaveAttribute('title', 'Edit the lab');

    fireEvent.click(half('Operate'));
    expect(onSwitch).not.toHaveBeenCalled();
    fireEvent.click(half('Edit'));
    expect(onSwitch).toHaveBeenCalledTimes(1);
  });

  test('holds only the mode that is not on', () => {
    const onSwitch = jest.fn();
    render(<ModeSwitch mode="operate" held onSwitch={onSwitch} />);
    expect(half('Operate')).toBeEnabled();
    expect(half('Edit')).toBeDisabled();
  });

  test('slides over only when it comes from the other mode', () => {
    const slides = () => screen.getByRole('group').classList.contains('mode-switch-slides');
    render(<ModeSwitch mode="operate" />).unmount();
    const same = render(<ModeSwitch mode="operate" />);
    expect(slides()).toBe(false);
    same.unmount();
    render(<ModeSwitch mode="edit" />);
    expect(slides()).toBe(true);
  });

  test('marks what waits to be applied', () => {
    const { rerender } = render(<ModeSwitch mode="operate" />);
    expect(screen.queryByLabelText('Changes not applied')).toBeNull();
    rerender(<ModeSwitch mode="operate" waiting />);
    expect(half('Edit')).toContainElement(screen.getByLabelText('Changes not applied'));
  });
});
