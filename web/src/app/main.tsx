import { BrowserRouter } from "react-router-dom";
import { createRoot } from "react-dom/client";
import "@/assets/styles/globals.css";
import { App } from "./app";
import { AppProviders } from "./providers";

const root = document.getElementById("root");
if (root)
  createRoot(root).render(
    <AppProviders>
      <BrowserRouter>
        <App />
      </BrowserRouter>
    </AppProviders>,
  );
