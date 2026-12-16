import { copyToClipboard } from './clipboard';

describe('copyToClipboard', () => {
  const secure = (value) =>
    Object.defineProperty(window, 'isSecureContext', { value, configurable: true });
  const api = (clipboard) =>
    Object.defineProperty(navigator, 'clipboard', { value: clipboard, configurable: true });

  afterEach(() => {
    secure(false);
    api(undefined);
    delete document.execCommand;
  });

  it('uses the clipboard API where the page has one', async () => {
    const writeText = jest.fn().mockResolvedValue();
    secure(true);
    api({ writeText });
    document.execCommand = jest.fn();
    expect(await copyToClipboard('s3cret')).toBe(true);
    expect(writeText).toHaveBeenCalledWith('s3cret');
    expect(document.execCommand).not.toHaveBeenCalled();
  });

  it('copies through a hidden field over plain HTTP, where there is no API', async () => {
    let copied = null;
    document.execCommand = jest.fn(() => {
      copied = document.querySelector('textarea').value;
      return true;
    });
    expect(await copyToClipboard('s3cret')).toBe(true);
    expect(copied).toBe('s3cret');
    expect(document.querySelector('textarea')).toBeNull();
  });

  it('falls back when the API refuses', async () => {
    secure(true);
    api({ writeText: jest.fn().mockRejectedValue(new Error('denied')) });
    document.execCommand = jest.fn(() => true);
    expect(await copyToClipboard('x')).toBe(true);
    expect(document.execCommand).toHaveBeenCalledWith('copy');
  });

  it('says so when nothing could copy', async () => {
    document.execCommand = jest.fn(() => false);
    expect(await copyToClipboard('x')).toBe(false);
    expect(await copyToClipboard(null)).toBe(false);
  });
});
