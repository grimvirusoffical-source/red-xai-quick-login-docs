import { createClientFromRequest } from 'npm:@base44/sdk@0.8.52';

const INTERNAL_CATEGORIES = ['__DRAGOON_SOURCE__', '__BASE44_PROJECTS__'];

export default async function (req) {
  try {
    const base44 = createClientFromRequest(req);
    const body = await req.json().catch(() => ({}));
    const action = body.action || 'fetchSecrets';

    // Check if request carries a Cross-Project Bridge Token (from another Base44 project, ChatGPT Action, or Grok tool)
    const authHeader = req.headers.get('Authorization') || '';
    const bearerToken = authHeader.startsWith('Bearer ') ? authHeader.slice(7).trim() : '';
    const bridgeToken = (body.bridgeToken || bearerToken || '').trim();

    if (action === 'fetchSecrets' || action === 'upsertExternalSecret') {
      if (!bridgeToken || !bridgeToken.startsWith('ql_bridge_')) {
        return Response.json(
          { error: 'Missing or invalid Quick Launch Bridge Token (expected ql_bridge_...)' },
          { status: 401 }
        );
      }

      // Match the long random UUID bridge token in ApiKeyVault
      const { items: tokenRecords } = await base44.asServiceRole.entities.ApiKeyVault.filter(
        { var_name: 'QUICKLAUNCH_BRIDGE_TOKEN', value: bridgeToken },
        { limit: 1 }
      );

      const tokenRecord = tokenRecords?.[0];
      if (!tokenRecord) {
        return Response.json({ error: 'Invalid or revoked Bridge Token' }, { status: 403 });
      }

      const ownerId = tokenRecord.created_by_id;

      if (action === 'upsertExternalSecret') {
        const varName = String(body.var_name || '')
          .trim()
          .toUpperCase()
          .replace(/[^A-Z0-9_]/g, '_');
        const value = String(body.value || '').trim();
        const category = String(body.category || 'Shared Base44').trim();
        if (!varName || !value) {
          return Response.json({ error: 'var_name and value are required' }, { status: 400 });
        }

        const { items: existing } = await base44.asServiceRole.entities.ApiKeyVault.filter(
          { created_by_id: ownerId, var_name: varName },
          { limit: 1 }
        );

        if (existing?.[0]) {
          await base44.asServiceRole.entities.ApiKeyVault.update(existing[0].id, {
            value,
            category,
            note: body.note || existing[0].note || 'Synced via Base44 Cross-Project Bridge',
          });
        } else {
          await base44.asServiceRole.entities.ApiKeyVault.create({
            var_name: varName,
            value,
            env_type: body.env_type || 'secret',
            category,
            note: body.note || 'Synced via Base44 Cross-Project Bridge',
          });
        }

        return Response.json({ ok: true, var_name: varName, category });
      }

      // Fetch all secrets belonging to this owner
      const { items: allVaultItems } = await base44.asServiceRole.entities.ApiKeyVault.filter(
        { created_by_id: ownerId },
        { limit: 300 }
      );

      const filterCategory = body.category || null;
      const filterNames = Array.isArray(body.names) ? new Set(body.names) : null;

      const secretsMap = {};
      const metadataList = [];

      for (const item of allVaultItems || []) {
        if (INTERNAL_CATEGORIES.includes(item.category)) continue;
        if (item.var_name === 'QUICKLAUNCH_BRIDGE_TOKEN') continue;
        if (filterCategory && filterCategory !== 'ALL' && item.category !== filterCategory) {
          continue;
        }
        if (filterNames && !filterNames.has(item.var_name)) continue;

        secretsMap[item.var_name] = item.value;
        metadataList.push({
          var_name: item.var_name,
          category: item.category || 'General',
          env_type: item.env_type || 'secret',
          note: item.note || '',
        });
      }

      return Response.json({
        ok: true,
        count: Object.keys(secretsMap).length,
        secrets: secretsMap,
        items: metadataList,
      });
    }

    // Authenticated UI operations inside Quick Launch
    const user = await base44.auth.me();
    if (!user) {
      return Response.json({ error: 'Unauthorized' }, { status: 401 });
    }

    if (action === 'getBridgeState') {
      const { items: existingTokens } = await base44.entities.ApiKeyVault.filter(
        { var_name: 'QUICKLAUNCH_BRIDGE_TOKEN' },
        { limit: 1 }
      );

      let tokenRec = existingTokens?.[0];
      if (!tokenRec) {
        const newToken = `ql_bridge_${crypto.randomUUID().replace(/-/g, '')}`;
        tokenRec = await base44.entities.ApiKeyVault.create({
          var_name: 'QUICKLAUNCH_BRIDGE_TOKEN',
          value: newToken,
          env_type: 'secret',
          category: 'Base44 Cross-Project',
          note: 'Master token used by your other Base44 projects to pull shared secrets',
        });
      }

      const { items: projectRecords } = await base44.entities.ApiKeyVault.filter(
        { category: '__BASE44_PROJECTS__' },
        { sort: '-created_date', limit: 100 }
      );

      const projects = (projectRecords || []).map((r) => {
        let parsed = {};
        try {
          parsed = JSON.parse(r.value || '{}');
        } catch {
          parsed = { name: r.var_name };
        }
        return {
          id: r.id,
          name: parsed.name || r.var_name,
          projectUrl: parsed.projectUrl || '',
          allowedCategories: parsed.allowedCategories || ['ALL'],
          createdAt: r.created_date,
        };
      });

      return Response.json({
        bridgeToken: tokenRec.value,
        projects,
      });
    }

    if (action === 'rotateBridgeToken') {
      const { items: existingTokens } = await base44.entities.ApiKeyVault.filter(
        { var_name: 'QUICKLAUNCH_BRIDGE_TOKEN' },
        { limit: 5 }
      );
      const newToken = `ql_bridge_${crypto.randomUUID().replace(/-/g, '')}`;

      if (existingTokens?.length) {
        await base44.entities.ApiKeyVault.update(existingTokens[0].id, {
          value: newToken,
        });
      } else {
        await base44.entities.ApiKeyVault.create({
          var_name: 'QUICKLAUNCH_BRIDGE_TOKEN',
          value: newToken,
          env_type: 'secret',
          category: 'Base44 Cross-Project',
          note: 'Master token used by your other Base44 projects to pull shared secrets',
        });
      }

      return Response.json({ bridgeToken: newToken });
    }

    if (action === 'addProject') {
      const name = String(body.name || '').trim();
      const projectUrl = String(body.projectUrl || '').trim();
      const allowedCategories = Array.isArray(body.allowedCategories)
        ? body.allowedCategories
        : ['ALL'];

      if (!name) {
        return Response.json({ error: 'Project name is required' }, { status: 400 });
      }

      const rec = await base44.entities.ApiKeyVault.create({
        var_name: `B44_PROJ_${name.toUpperCase().replace(/[^A-Z0-9]+/g, '_')}`,
        value: JSON.stringify({ name, projectUrl, allowedCategories }),
        env_type: 'variable',
        category: '__BASE44_PROJECTS__',
        note: projectUrl || 'Connected Base44 Project',
      });

      return Response.json({
        project: {
          id: rec.id,
          name,
          projectUrl,
          allowedCategories,
        },
      });
    }

    if (action === 'removeProject') {
      if (!body.id) {
        return Response.json({ error: 'Missing project id' }, { status: 400 });
      }
      await base44.entities.ApiKeyVault.delete(body.id);
      return Response.json({ ok: true });
    }

    return Response.json({ error: `Unknown action: ${action}` }, { status: 400 });
  } catch (error) {
    return Response.json({ error: error.message || 'Internal server error' }, { status: 500 });
  }
}