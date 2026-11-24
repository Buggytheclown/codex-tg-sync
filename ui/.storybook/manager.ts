import { addons } from "storybook/manager-api";
import { createCatalogTheme } from "./theme";

addons.setConfig({ theme: createCatalogTheme() });
