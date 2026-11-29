import { ArrowUpRight } from "lucide-react";
import { Link } from "react-router-dom";
import {
  Card,
  CardAction,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { SETTINGS_LINKS } from "@/utils/constants";

export function SettingsPage() {
  return (
    <section className="grid max-w-3xl gap-5">
      <header className="dashboard-heading">
        <h1>Settings</h1>
      </header>
      <ul className="grid gap-4 sm:grid-cols-2">
        {SETTINGS_LINKS.map(({ path, label, description }) => (
          <li key={path}>
            <Link
              to={path}
              className="group block h-full rounded-xl focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring"
            >
              <Card className="h-full">
                <CardHeader>
                  <CardTitle>
                    <h2 className="group-hover:underline underline-offset-4">
                      {label}
                    </h2>
                  </CardTitle>
                  <CardDescription>{description}</CardDescription>
                  <CardAction>
                    <ArrowUpRight
                      aria-hidden="true"
                      className="size-4 text-muted-foreground"
                    />
                  </CardAction>
                </CardHeader>
              </Card>
            </Link>
          </li>
        ))}
      </ul>
    </section>
  );
}
