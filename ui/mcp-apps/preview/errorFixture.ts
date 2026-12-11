import type { ErrorViewResult } from '../src/errortracking/types';

export const trackedError: ErrorViewResult = {
  id: 141,
  projectName: 'shop-api',
  exceptionType: 'KeyError',
  message: "'hoodie'",
  eventCount: 97,
  firstSeen: '2026-12-06T14:02:00Z',
  lastSeen: '2026-12-08T09:41:00Z',
  latestEvent: {
    frames: [
      { filename: 'shop/catalog.py', function: 'get_price', lineno: 42, inApp: true },
      { filename: 'shop/orders.py', function: 'create_order', lineno: 18, inApp: true },
      { filename: 'shop/app.py', function: 'checkout', lineno: 77, inApp: true },
      { filename: 'flask/app.py', function: 'dispatch_request', lineno: 865, inApp: false },
    ],
  },
};
