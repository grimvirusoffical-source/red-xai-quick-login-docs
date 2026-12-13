// formValues turns a <form> into a plain object. Unchecked boxes are absent (so falsy).
export function formValues(form, FormDataImpl = globalThis.FormData) {
  const out = {};
  for (const [k, v] of new FormDataImpl(form).entries()) {
    if (typeof v !== 'string') continue; // files are read by the action from the element
    out[k] = v;
  }
  return out;
}

// rotateIdem gives a payment form a new idempotency key after the server DEFINITIVELY refused the
// payment (HTTP 402). The old key is tied to the failed order and could never succeed; a network
// error or a 5xx keeps the key, so a retry cannot charge twice.
export function rotateIdem(el, makeKey) {
  const f = el && el.querySelector && el.querySelector('input[name=idem]');
  if (f) f.value = makeKey();
}

// payGuard wraps a payment action: on a 402 it rotates the key and rethrows.
export function payGuard(prefix, makeKey, fn) {
  return async (ctx, ds, v, el, ev) => {
    try { return await fn(ctx, ds, v, el, ev); } catch (e) {
      if (e && e.status === 402) rotateIdem(el, () => makeKey(prefix));
      throw e;
    }
  };
}
