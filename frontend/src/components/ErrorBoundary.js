import React from 'react';
import ErrorPage from '../pages/ErrorPage';

// What React does with an exception thrown while a page draws is to take the
// whole tree away, a blank window with nothing to click. This keeps the bar
// and says what failed, as the error page does for a route or a request.
class ErrorBoundary extends React.Component {
  constructor(props) {
    super(props);
    this.state = { error: null };
  }

  static getDerivedStateFromError(error) {
    return { error };
  }

  // The error goes when the address does. A prop and not a key: a key would
  // make every page anew at each change of address, a driver picked in the
  // catalogue for one.
  componentDidUpdate(prev) {
    if (this.state.error && prev.resetKey !== this.props.resetKey) this.setState({ error: null });
  }

  componentDidCatch(error, info) {
    console.error('The page could not be drawn:', error, info?.componentStack);
  }

  render() {
    const { error } = this.state;
    if (!error) return this.props.children;
    const what = error?.message ? `: ${error.message}` : '';
    return (
      <ErrorPage
        statusCode={500}
        rawMessage={`This page could not be drawn${what}. Reloading it may be enough.`}
      />
    );
  }
}

export default ErrorBoundary;
