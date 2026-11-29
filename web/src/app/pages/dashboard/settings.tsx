import { Link } from "react-router-dom";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";

export function SettingsPage() {
  return (
    <section className="grid max-w-2xl gap-5">
      <header className="dashboard-heading"><h1>Settings</h1></header>
      <Card>
        <CardHeader><CardTitle><h2>Sharing</h2></CardTitle></CardHeader>
        <CardContent>
          <Link to="/settings/sharing" className="text-sm underline underline-offset-4">Manage sharing and backups</Link>
        </CardContent>
      </Card>
    </section>
  );
}
