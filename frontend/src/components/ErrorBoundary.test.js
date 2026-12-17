import { useEffect } from 'react';
import { render, screen } from '@testing-library/react';
import ErrorBoundary from './ErrorBoundary';

// The error page brings the app's bar and the router with it: here only what
// it is told matters.
jest.mock('../pages/ErrorPage', () => ({ statusCode, rawMessage }) => (
  <div role="alert">
    {statusCode} {rawMessage}
  </div>
));

const Broken = () => {
  throw new Error('nodes is not iterable');
};

describe('ErrorBoundary', () => {
  let spy;
  beforeEach(() => {
    spy = jest.spyOn(console, 'error').mockImplementation(() => {});
  });
  afterEach(() => spy.mockRestore());

  it('draws its children when nothing fails', () => {
    render(
      <ErrorBoundary>
        <p>the lab</p>
      </ErrorBoundary>
    );
    expect(screen.getByText('the lab')).toBeInTheDocument();
  });

  it('shows the error page in place of a page that threw while drawing', () => {
    render(
      <ErrorBoundary>
        <Broken />
      </ErrorBoundary>
    );
    expect(screen.getByRole('alert')).toHaveTextContent(
      '500 This page could not be drawn: nodes is not iterable. Reloading it may be enough.'
    );
  });

  it('lets the next address draw, and keeps a page that did not fail as it is', () => {
    let mounts = 0;
    const Counted = () => {
      useEffect(() => {
        mounts += 1;
      }, []);
      return <p>the catalogue</p>;
    };
    const { rerender } = render(
      <ErrorBoundary resetKey="/drivers">
        <Counted />
      </ErrorBoundary>
    );
    rerender(
      <ErrorBoundary resetKey="/drivers/FRRRouterDriver">
        <Counted />
      </ErrorBoundary>
    );
    expect(mounts).toBe(1);
    rerender(
      <ErrorBoundary resetKey="/lab">
        <Broken />
      </ErrorBoundary>
    );
    expect(screen.getByRole('alert')).toBeInTheDocument();
    rerender(
      <ErrorBoundary resetKey="/">
        <p>the main page</p>
      </ErrorBoundary>
    );
    expect(screen.getByText('the main page')).toBeInTheDocument();
  });
});
