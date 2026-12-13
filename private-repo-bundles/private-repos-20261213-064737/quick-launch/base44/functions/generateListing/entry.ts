import { createClientFromRequest } from 'npm:@base44/sdk@0.8.52';

const platformNames = {
  app_store: 'Apple App Store',
  google_play: 'Google Play Store',
  microsoft_store: 'Microsoft Store',
  steam: 'Steam',
  mac_app_store: 'Mac App Store',
  amazon_appstore: 'Amazon Appstore',
  samsung_galaxy: 'Samsung Galaxy Store',
  epic_games: 'Epic Games Store',
  itch_io: 'itch.io',
  huawei_appgallery: 'Huawei AppGallery',
  meta_quest: 'Meta Quest Store',
  chrome_web_store: 'Chrome Web Store',
  playstation_store: 'PlayStation Store',
  xbox_store: 'Xbox Store',
  nintendo_eshop: 'Nintendo eShop',
  fdroid: 'F-Droid',
};

export default async function(req) {
  try {
    const base44 = createClientFromRequest(req);
    const user = await base44.auth.me();
    if (!user) return Response.json({ error: 'Unauthorized' }, { status: 401 });

    const body = await req.json();
    const { appId, platform, platformLabel, aiDescription } = body;
    if (!appId || !platform) return Response.json({ error: 'appId and platform required' }, { status: 400 });

    const app = await base44.entities.App.get(appId);
    const platformName = platformLabel || platformNames[platform] || platform;
    const pastedAiContext = aiDescription ?? app.ai_description ?? '';

    const prompt = `You are an expert app store optimization (ASO) specialist. Generate a complete, polished, store-ready listing for the app "${app.name}" on ${platformName}.

App details:
- Name: ${app.name}
- Tagline: ${app.tagline || ''}
- Description: ${app.description || ''}
- Category: ${app.category || ''}
${pastedAiContext ? `\nDetailed AI Description / What the App Does (use this thoroughly to craft accurate features, hooks, and keywords):\n${pastedAiContext}\n` : ''}

Generate every field below, optimized for ${platformName}'s character limits and conventions. The copy must be professional, compelling, and ready to paste directly into the store console with no editing needed.

- title: The app name as it should appear in the store (concise, under 30 characters)
- subtitle: A short catchy subtitle or promotional tagline (under 30 characters)
- short_description: A concise one-line description (for stores that use a short description field)
- full_description: A compelling, well-structured full description with an opening hook, feature highlights as bullet-style paragraphs, and a closing call to action (300-500 words)
- keywords: Comma-separated ASO keywords (under 100 characters total)
- whats_new: Release notes for the initial launch version
- promotional_text: Short promotional text for the store listing
- privacy_url: A suggested privacy policy URL placeholder
- category: The best store category for this app on ${platformName}`;

    const result = await base44.asServiceRole.integrations.Core.InvokeLLM({
      prompt,
      response_json_schema: {
        type: 'object',
        properties: {
          title: { type: 'string' },
          subtitle: { type: 'string' },
          short_description: { type: 'string' },
          full_description: { type: 'string' },
          keywords: { type: 'string' },
          whats_new: { type: 'string' },
          promotional_text: { type: 'string' },
          privacy_url: { type: 'string' },
          category: { type: 'string' },
        },
        required: ['title', 'subtitle', 'short_description', 'full_description', 'keywords', 'whats_new', 'promotional_text', 'category'],
      },
    });

    return Response.json({ listing: result });
  } catch (error) {
    return Response.json({ error: error.message }, { status: 500 });
  }
}