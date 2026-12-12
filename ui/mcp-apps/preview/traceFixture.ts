import type { TraceViewResult, TraceSpan } from '../src/trace/types';

const FIXED_SPAN_NAMES = [
  'POST /checkout/batch',
  'checkout batch',
  'process payment batch',
  'authorize payment',
] as const;

const FIXED_DURATIONS = [32800, 32600, 13700, 12000] as const;

function spanStartOffsetMs(index: number): number {
  if (index < 2) return index * 12;
  if (index === 2) return 18400;
  if (index === 3) return 19400;
  return (index * 137) % 31000;
}

export const trace: TraceViewResult = {
  traceId: '4bf92f3577b34da6a3ce929d0e0e4736',
  datasourceUid: 'tempo-demo',
  focusSpanId: '0000000000000003',
  grafanaUrl: 'https://example.grafana.net/explore',
  spans: Array.from(
    { length: 12000 },
    (_, index): TraceSpan => ({
      id: index.toString(16).padStart(16, '0'),
      parentId: index === 0 ? undefined : (index < 4 ? index - 1 : 1).toString(16).padStart(16, '0'),
      name: FIXED_SPAN_NAMES[index] ?? `process item #${index}`,
      serviceName: [
        'frontend',
        'checkoutservice',
        'paymentservice',
        'paymentservice',
        'inventoryservice',
        'cartservice',
        'shippingservice',
        'taxservice',
      ][index % 8],
      startTimeMs: 1720000000000 + spanStartOffsetMs(index),
      durationMs: FIXED_DURATIONS[index] ?? 25 + ((index * 73) % 1700),
      status: index === 3 ? 'error' : 'ok',
      attributes: index === 3 ? { 'rpc.system': 'grpc', 'rpc.method': 'Authorize' } : {},
      events:
        index === 3
          ? [
              {
                name: 'exception',
                timeMs: 1720000031400,
                attributes: {
                  'exception.type': 'java.net.SocketTimeoutException',
                  'exception.message': 'Payment gateway did not respond within 12000 ms',
                  'exception.stacktrace':
                    'java.net.SocketTimeoutException: Read timed out\n    at sun.nio.ch.NioSocketImpl.timedRead(NioSocketImpl.java:288)\n    at com.example.payments.GatewayClient.authorize(GatewayClient.java:142)\n    at com.example.payments.PaymentService.authorize(PaymentService.java:87)',
                },
              },
            ]
          : [],
    })
  ),
};
