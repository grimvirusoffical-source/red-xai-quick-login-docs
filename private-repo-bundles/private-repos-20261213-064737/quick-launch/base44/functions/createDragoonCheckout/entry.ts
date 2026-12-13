import Stripe from 'npm:stripe@17.7.0';
import { secrets } from 'base44:runtime';

// Complete Live GenDragoonSSD Stripe Catalog (all 18 live products & 47 prices)
const CATALOG_KEY_TO_PRICE = {
  'one_time|remove_ads': { priceId: 'price_1UQQ9cIpkwStQhHMzHMSxBP2', mode: 'payment' },
  'byo|year': { priceId: 'price_1UQQ9aIpkwStQhHMIsUNQyvu', mode: 'subscription' },
  'byo|month': { priceId: 'price_1UQQ9XIpkwStQhHMDeMEiHc7', mode: 'subscription' },
  'workspace|year': { priceId: 'price_1UQQ6cIpkwStQhHMssE2dXWG', mode: 'subscription' },
  'workspace|month': { priceId: 'price_1UQQ4aIpkwStQhHMJr6OpvDD', mode: 'subscription' },

  // Performance Tiers
  'performance|lite|year': { priceId: 'price_1UQQ9AIpkwStQhHMfF1FADIj', mode: 'subscription' },
  'performance|lite|month': { priceId: 'price_1UQQ98IpkwStQhHMsn23onnv', mode: 'subscription' },
  'performance|boost|year': { priceId: 'price_1UQQ9FIpkwStQhHMD0ACJeto', mode: 'subscription' },
  'performance|boost|month': { priceId: 'price_1UQQ9CIpkwStQhHMMf68qZWY', mode: 'subscription' },
  'performance|turbo|year': { priceId: 'price_1UQQ9KIpkwStQhHMGlww9rmK', mode: 'subscription' },
  'performance|turbo|month': { priceId: 'price_1UQQ9IIpkwStQhHMiVkbEONt', mode: 'subscription' },
  'performance|ultra|year': { priceId: 'price_1UQQ9QIpkwStQhHMRiXnVkEs', mode: 'subscription' },
  'performance|ultra|month': { priceId: 'price_1UQQ9NIpkwStQhHM0G96OUKf', mode: 'subscription' },
  'performance|max|year': { priceId: 'price_1UQQ9UIpkwStQhHMOFfuDoEA', mode: 'subscription' },
  'performance|max|month': { priceId: 'price_1UQQ9SIpkwStQhHMj9ulYRVN', mode: 'subscription' },

  // Storage 100GB
  'storage|bundle|100GB|year': { priceId: 'price_1UQQ6oIpkwStQhHMh8Duu567', mode: 'subscription' },
  'storage|bundle|100GB|month': { priceId: 'price_1UQQ6lIpkwStQhHMA07nDrXY', mode: 'subscription' },
  'storage|standard|100GB|year': { priceId: 'price_1UQQ6jIpkwStQhHMpMGFFHYm', mode: 'subscription' },
  'storage|standard|100GB|month': { priceId: 'price_1UQQ6gIpkwStQhHMqfOrkllq', mode: 'subscription' },

  // Storage 200GB
  'storage|bundle|200GB|year': { priceId: 'price_1UQQ6yIpkwStQhHMUgTno8zG', mode: 'subscription' },
  'storage|bundle|200GB|month': { priceId: 'price_1UQQ6vIpkwStQhHMnHxfH9et', mode: 'subscription' },
  'storage|standard|200GB|year': { priceId: 'price_1UQQ6tIpkwStQhHM6027tqst', mode: 'subscription' },
  'storage|standard|200GB|month': { priceId: 'price_1UQQ6qIpkwStQhHMbTE82Woy', mode: 'subscription' },

  // Storage 300GB
  'storage|bundle|300GB|year': { priceId: 'price_1UQQ77IpkwStQhHMOxh8h0dz', mode: 'subscription' },
  'storage|bundle|300GB|month': { priceId: 'price_1UQQ75IpkwStQhHMuVoAqhCN', mode: 'subscription' },
  'storage|standard|300GB|year': { priceId: 'price_1UQQ72IpkwStQhHMZZlzICIZ', mode: 'subscription' },
  'storage|standard|300GB|month': { priceId: 'price_1UQQ70IpkwStQhHMevcseqIU', mode: 'subscription' },

  // Storage 500GB
  'storage|bundle|500GB|year': { priceId: 'price_1UQQ7GIpkwStQhHMBhO1OaSu', mode: 'subscription' },
  'storage|bundle|500GB|month': { priceId: 'price_1UQQ7EIpkwStQhHM4LVh6UDi', mode: 'subscription' },
  'storage|standard|500GB|year': { priceId: 'price_1UQQ7CIpkwStQhHMj00oQPJB', mode: 'subscription' },
  'storage|standard|500GB|month': { priceId: 'price_1UQQ79IpkwStQhHMO4DaQwUp', mode: 'subscription' },

  // Storage 1TB
  'storage|bundle|1TB|year': { priceId: 'price_1UQQ7uIpkwStQhHMIOiVjvhB', mode: 'subscription' },
  'storage|bundle|1TB|month': { priceId: 'price_1UQQ7OIpkwStQhHMfrDAuC7w', mode: 'subscription' },
  'storage|standard|1TB|year': { priceId: 'price_1UQQ7LIpkwStQhHMFAu2mMPv', mode: 'subscription' },
  'storage|standard|1TB|month': { priceId: 'price_1UQQ7JIpkwStQhHM0xtSffYn', mode: 'subscription' },

  // Storage 2TB
  'storage|bundle|2TB|year': { priceId: 'price_1UQQ83IpkwStQhHM9GmyT11Z', mode: 'subscription' },
  'storage|bundle|2TB|month': { priceId: 'price_1UQQ81IpkwStQhHMOenrkaV2', mode: 'subscription' },
  'storage|standard|2TB|year': { priceId: 'price_1UQQ7zIpkwStQhHMFKsUhMe0', mode: 'subscription' },
  'storage|standard|2TB|month': { priceId: 'price_1UQQ7wIpkwStQhHMdcomRf5R', mode: 'subscription' },

  // Storage 3TB
  'storage|bundle|3TB|year': { priceId: 'price_1UQQ8EIpkwStQhHMX2qbFWFK', mode: 'subscription' },
  'storage|bundle|3TB|month': { priceId: 'price_1UQQ8BIpkwStQhHMzB0fRqhq', mode: 'subscription' },
  'storage|standard|3TB|year': { priceId: 'price_1UQQ89IpkwStQhHMEYJbNGe5', mode: 'subscription' },
  'storage|standard|3TB|month': { priceId: 'price_1UQQ87IpkwStQhHM3POitnAb', mode: 'subscription' },

  // Storage 4TB
  'storage|bundle|4TB|year': { priceId: 'price_1UQQ8YIpkwStQhHMrvsjyFRW', mode: 'subscription' },
  'storage|bundle|4TB|month': { priceId: 'price_1UQQ8VIpkwStQhHMVKIUjPIv', mode: 'subscription' },
  'storage|standard|4TB|year': { priceId: 'price_1UQQ8TIpkwStQhHMxCfSb37O', mode: 'subscription' },
  'storage|standard|4TB|month': { priceId: 'price_1UQQ8QIpkwStQhHMF5vmkCuS', mode: 'subscription' },

  // Storage 5TB
  'storage|bundle|5TB|year': { priceId: 'price_1UQQ8jIpkwStQhHM3mW82UG7', mode: 'subscription' },
  'storage|bundle|5TB|month': { priceId: 'price_1UQQ8gIpkwStQhHMdkBfZB9k', mode: 'subscription' },
  'storage|standard|5TB|year': { priceId: 'price_1UQQ8dIpkwStQhHMwJMwprMK', mode: 'subscription' },
  'storage|standard|5TB|month': { priceId: 'price_1UQQ8aIpkwStQhHMzTC4Gmok', mode: 'subscription' },

  // Storage 6TB
  'storage|bundle|6TB|year': { priceId: 'price_1UQQ8tIpkwStQhHMB0h87mY5', mode: 'subscription' },
  'storage|bundle|6TB|month': { priceId: 'price_1UQQ8qIpkwStQhHMDimEXRB0', mode: 'subscription' },
  'storage|standard|6TB|year': { priceId: 'price_1UQQ8nIpkwStQhHMVo6Rz5Nt', mode: 'subscription' },
  'storage|standard|6TB|month': { priceId: 'price_1UQQ8lIpkwStQhHM2tBzch53', mode: 'subscription' },
};

export default async function(req) {
  try {
    const appOrigin = req.headers.get('X-Base44-App-Url');
    if (!appOrigin) {
      console.error('Missing X-Base44-App-Url header');
      return Response.json(
        { error: 'Missing X-Base44-App-Url header' },
        { status: 400 }
      );
    }

    const body = await req.json();
    if (body?.action === 'catalog') {
      return Response.json({ catalog: CATALOG_KEY_TO_PRICE });
    }

    const {
      catalogKey,
      priceId,
      lineItems,
      mode: requestedMode,
      returnPath = '/',
    } = body || {};

    const stripeSecret = secrets.get('STRIPE_SECRET_KEY');
    const appId = secrets.get('BASE44_APP_ID') || '';
    const stripe = new Stripe(stripeSecret);

    let resolvedLineItems = [];
    let sessionMode = requestedMode || 'subscription';

    if (Array.isArray(lineItems) && lineItems.length > 0) {
      for (const item of lineItems) {
        if (item.priceId || item.price) {
          resolvedLineItems.push({
            price: item.priceId || item.price,
            quantity: item.quantity || 1,
          });
        } else if (item.catalogKey && CATALOG_KEY_TO_PRICE[item.catalogKey]) {
          const entry = CATALOG_KEY_TO_PRICE[item.catalogKey];
          if (entry.mode === 'payment') sessionMode = 'payment';
          resolvedLineItems.push({
            price: entry.priceId,
            quantity: item.quantity || 1,
          });
        }
      }
    } else if (priceId) {
      resolvedLineItems.push({ price: priceId, quantity: 1 });
      if (priceId === 'price_1UQQ9cIpkwStQhHMzHMSxBP2') {
        sessionMode = 'payment';
      }
    } else {
      const entry =
        CATALOG_KEY_TO_PRICE[catalogKey] ||
        CATALOG_KEY_TO_PRICE['storage|bundle|1TB|month'];
      sessionMode = entry.mode;
      resolvedLineItems.push({ price: entry.priceId, quantity: 1 });
    }

    const baseUrl = appOrigin.replace(/\/$/, '');
    const cleanPath = returnPath.startsWith('/') ? returnPath : `/${returnPath}`;

    const sessionConfig = {
      mode: sessionMode,
      line_items: resolvedLineItems,
      success_url: `${baseUrl}${cleanPath}?dragoon_checkout=success&session_id={CHECKOUT_SESSION_ID}`,
      cancel_url: `${baseUrl}${cleanPath}?dragoon_checkout=cancelled`,
      metadata: {
        base44_app_id: appId,
        service: 'GenDragoonSSD',
        catalogKey: catalogKey || 'custom',
      },
    };

    if (sessionMode === 'subscription') {
      sessionConfig.subscription_data = {
        metadata: {
          base44_app_id: appId,
          service: 'GenDragoonSSD',
          catalogKey: catalogKey || 'custom',
        },
      };
    }

    const session = await stripe.checkout.sessions.create(sessionConfig);
    return Response.json({ url: session.url, sessionId: session.id });
  } catch (error) {
    console.error('Stripe checkout error:', error);
    return Response.json({ error: error.message }, { status: 500 });
  }
}