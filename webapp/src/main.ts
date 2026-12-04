import { defineNginxUIPlugin, registerPlugin } from "@nginxui/plugin-sdk";
import FileManager from "./FileManagerPage.vue";
import Settings from "./Settings.vue";

registerPlugin(
  "io.github.aurakomputer.filemanager",
  defineNginxUIPlugin({
    setup(registry) {
      registry.registerRoute({
        path: "filemanager",
        name: "FileManager",
        component: FileManager,
        meta: { title: "File Manager" },
      });

      // Mendaftarkan panel pengaturan ke halaman Settings/Preference plugin
      // registry.registerSettingsPanel(Settings);
    },
    teardown() {},
  }),
);
