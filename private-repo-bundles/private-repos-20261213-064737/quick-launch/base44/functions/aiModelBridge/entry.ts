import { createClientFromRequest } from 'npm:@base44/sdk@0.8.52';

function maskKey(val) {
  if (!val || val.length < 8) return '••••••••';
  return `${val.slice(0, 5)}••••${val.slice(-4)}`;
}

export default async function (req) {
  try {
    const base44 = createClientFromRequest(req);
    const user = await base44.auth.me();
    if (!user) {
      return Response.json({ error: 'Unauthorized' }, { status: 401 });
    }

    const body = await req.json().catch(() => ({}));
    const action = body.action || 'status';

    const { items: vaultItems } = await base44.entities.ApiKeyVault.filter(
      {
        var_name: {
          $in: ['OPENAI_API_KEY', 'CHATGPT_API_KEY', 'XAI_API_KEY', 'GROK_API_KEY'],
        },
      },
      { limit: 20 }
    );

    const findKey = (names) => {
      const rec = (vaultItems || []).find((i) => names.includes(i.var_name) && i.value?.trim());
      return rec || null;
    };

    const openaiRec = findKey(['OPENAI_API_KEY', 'CHATGPT_API_KEY']);
    const grokRec = findKey(['XAI_API_KEY', 'GROK_API_KEY']);

    if (action === 'status') {
      return Response.json({
        chatgpt: {
          connected: Boolean(openaiRec),
          varName: openaiRec?.var_name || 'OPENAI_API_KEY',
          masked: openaiRec ? maskKey(openaiRec.value) : null,
        },
        grok: {
          connected: Boolean(grokRec),
          varName: grokRec?.var_name || 'XAI_API_KEY',
          masked: grokRec ? maskKey(grokRec.value) : null,
        },
      });
    }

    if (action === 'saveProviderKey') {
      const provider = body.provider; // 'chatgpt' | 'grok'
      const apiKey = String(body.apiKey || '').trim();
      if (!apiKey) {
        return Response.json({ error: 'API key is required' }, { status: 400 });
      }

      const varName = provider === 'grok' ? 'XAI_API_KEY' : 'OPENAI_API_KEY';
      const existing = provider === 'grok' ? grokRec : openaiRec;

      if (existing) {
        await base44.entities.ApiKeyVault.update(existing.id, {
          var_name: varName,
          value: apiKey,
          env_type: 'secret',
          category: 'AI & LLMs',
          note:
            provider === 'grok'
              ? 'xAI Grok API key (shared across Base44 projects)'
              : 'OpenAI ChatGPT API key (shared across Base44 projects)',
        });
      } else {
        await base44.entities.ApiKeyVault.create({
          var_name: varName,
          value: apiKey,
          env_type: 'secret',
          category: 'AI & LLMs',
          note:
            provider === 'grok'
              ? 'xAI Grok API key (shared across Base44 projects)'
              : 'OpenAI ChatGPT API key (shared across Base44 projects)',
        });
      }

      return Response.json({
        ok: true,
        provider,
        varName,
        masked: maskKey(apiKey),
      });
    }

    if (action === 'chat') {
      const prompt = String(body.prompt || '').trim();
      const target = body.provider || 'both'; // 'chatgpt' | 'grok' | 'both'
      const includeContext = Boolean(body.includeContext);

      if (!prompt || prompt.length > 8000) {
        return Response.json(
          { error: 'Please provide a prompt under 8,000 characters.' },
          { status: 400 }
        );
      }

      let contextBlock = '';
      if (includeContext) {
        const { items: apps } = await base44.entities.App.filter({}, { limit: 20 });
        const { items: allKeys } = await base44.entities.ApiKeyVault.filter(
          { category: { $ne: '__DRAGOON_SOURCE__' } },
          { limit: 100 }
        );
        const appNames = (apps || []).map((a) => `${a.name} (${a.tagline || 'app'})`).join(', ');
        const keyNames = (allKeys || [])
          .filter((k) => k.category !== '__BASE44_PROJECTS__')
          .map((k) => `${k.var_name} [${k.category || 'General'}]`)
          .join(', ');

        contextBlock = `Context from user's Quick Launch workspace:\n- Apps in launch: ${
          appNames || 'None yet'
        }\n- Vault Secrets & Env Vars available across Base44 projects: ${
          keyNames || 'None yet'
        }\n\n`;
      }

      const fullPrompt = `${contextBlock}${prompt}`;

      const callChatGpt = async () => {
        if (openaiRec?.value) {
          const res = await fetch('https://api.openai.com/v1/chat/completions', {
            method: 'POST',
            headers: {
              Authorization: `Bearer ${openaiRec.value}`,
              'Content-Type': 'application/json',
            },
            body: JSON.stringify({
              model: body.openaiModel || 'gpt-4o-mini',
              messages: [
                {
                  role: 'system',
                  content:
                    'You are ChatGPT connected directly to the user’s Quick Launch & Base44 multi-project hub. Give concise, actionable answers.',
                },
                { role: 'user', content: fullPrompt },
              ],
            }),
            signal: AbortSignal.timeout(25000),
          });
          if (!res.ok) {
            const errData = await res.json().catch(() => ({}));
            throw new Error(errData.error?.message || `OpenAI HTTP ${res.status}`);
          }
          const data = await res.json();
          return {
            source: `OpenAI Direct (${body.openaiModel || 'gpt-4o-mini'})`,
            text: data.choices?.[0]?.message?.content || '',
          };
        }

        // Fallback to built-in LLM bridge when no custom OPENAI_API_KEY is stored yet
        const text = await base44.asServiceRole.integrations.Core.InvokeLLM({
          prompt: `[Acting as ChatGPT assistant connected to Quick Launch]\n\n${fullPrompt}`,
        });
        return {
          source: 'ChatGPT Bridge (Built-in — add OPENAI_API_KEY in vault for direct OpenAI billing)',
          text: typeof text === 'string' ? text : JSON.stringify(text),
        };
      };

      const callGrok = async () => {
        if (grokRec?.value) {
          const res = await fetch('https://api.x.ai/v1/chat/completions', {
            method: 'POST',
            headers: {
              Authorization: `Bearer ${grokRec.value}`,
              'Content-Type': 'application/json',
            },
            body: JSON.stringify({
              model: body.grokModel || 'grok-3-latest',
              messages: [
                {
                  role: 'system',
                  content:
                    'You are Grok (by xAI) connected directly to the user’s Quick Launch & Base44 multi-project hub. Be sharp, direct, technical, and helpful.',
                },
                { role: 'user', content: fullPrompt },
              ],
            }),
            signal: AbortSignal.timeout(25000),
          });
          if (!res.ok) {
            const errData = await res.json().catch(() => ({}));
            throw new Error(errData.error?.message || `xAI Grok HTTP ${res.status}`);
          }
          const data = await res.json();
          return {
            source: `xAI Grok Direct (${body.grokModel || 'grok-3-latest'})`,
            text: data.choices?.[0]?.message?.content || '',
          };
        }

        // Fallback when XAI_API_KEY isn't set yet
        const text = await base44.asServiceRole.integrations.Core.InvokeLLM({
          prompt: `[Acting as Grok (xAI) technical assistant connected to Quick Launch]\n\n${fullPrompt}`,
        });
        return {
          source: 'Grok Bridge (Built-in — add XAI_API_KEY in vault for direct xAI API)',
          text: typeof text === 'string' ? text : JSON.stringify(text),
        };
      };

      const results = {};
      const tasks = [];

      if (target === 'chatgpt' || target === 'both') {
        tasks.push(
          callChatGpt()
            .then((r) => {
              results.chatgpt = r;
            })
            .catch((e) => {
              results.chatgpt = { error: e.message };
            })
        );
      }

      if (target === 'grok' || target === 'both') {
        tasks.push(
          callGrok()
            .then((r) => {
              results.grok = r;
            })
            .catch((e) => {
              results.grok = { error: e.message };
            })
        );
      }

      await Promise.allSettled(tasks);
      return Response.json({ results });
    }

    return Response.json({ error: `Unknown action: ${action}` }, { status: 400 });
  } catch (error) {
    return Response.json({ error: error.message || 'Internal server error' }, { status: 500 });
  }
}