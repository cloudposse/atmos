# Customize the portal

Choose Geist Light, Geist Dark, or the system preference under **Settings → Appearance**.
To change the theme itself, edit [themes.tsx](../backstage/themes.tsx) for Material UI
or [geist.css](../backstage/geist.css) for Backstage UI. The fonts ship in the image.

[portalModules.tsx](../backstage/portalModules.tsx) registers the navigation, themes,
CI/CD tab, and TechDocs extensions. The catalog page is customized in
[PortalCatalog.tsx](../backstage/PortalCatalog.tsx).

Rebuild and replace the Backstage container from the example directory.
The Git and AWS emulators and the Actions runner can stay running.

```shell
atmos container build backstage -s local
atmos container down backstage -s local
atmos container up backstage -s local
```
