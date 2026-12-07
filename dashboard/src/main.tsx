import { createRoot } from "react-dom/client";
import App from "./App.tsx";
import "./index.css";
import { applyBrand, loadAppConfig } from "./lib/appConfig";

loadAppConfig().then((cfg) => {
  applyBrand(cfg);
  createRoot(document.getElementById("root")!).render(<App />);
});
