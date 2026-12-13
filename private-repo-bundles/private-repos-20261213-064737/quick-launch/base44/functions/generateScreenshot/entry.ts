import { createClientFromRequest } from 'npm:@base44/sdk@0.8.52';

const deviceStyles = {
  phone: 'iPhone smartphone',
  tablet: 'iPad tablet',
  desktop: 'desktop computer',
};

export default async function(req) {
  try {
    const base44 = createClientFromRequest(req);
    const user = await base44.auth.me();
    if (!user) return Response.json({ error: 'Unauthorized' }, { status: 401 });

    const body = await req.json();
    const { appName, description, device } = body;
    if (!appName) return Response.json({ error: 'appName required' }, { status: 400 });

    const deviceStyle = deviceStyles[device] || deviceStyles.phone;
    const prompt = `A clean, professional app store screenshot mockup for an app called "${appName}". ${description ? 'The app is described as: ' + description + '.' : ''} Show the app's main screen rendered on a ${deviceStyle} with a beautiful, modern, polished UI, soft shadows, generous whitespace, and a light neutral background. High quality, app store ready, no watermarks, no text overlays.`;

    const result = await base44.asServiceRole.integrations.Core.GenerateImage({ prompt });
    return Response.json({ url: result.url });
  } catch (error) {
    return Response.json({ error: error.message }, { status: 500 });
  }
}