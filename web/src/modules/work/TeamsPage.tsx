import { useEffect, useState } from "react";
import { message } from "../../lib/api";
import { ErrorBox, SectionTitle } from "../../components/ui";
import { workApi } from "./model";
import { AbsencesPanel, TeamsPanel } from "./Teams";
import "./work.css";

/** WorkTeams is who plans together, and when they are away. */
export default function WorkTeams() {
  const [admin, setAdmin] = useState<boolean | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    workApi
      .settings()
      .then((s) => setAdmin(s.canAdminister))
      .catch((e) => {
        setError(message(e));
        setAdmin(false);
      });
  }, []);
  return (
    <div className="work-page">
      <SectionTitle
        helpDoc="work"
        eyebrow="WORK"
        title="Teams"
        description="The people who plan together, their hours a week and the time they are away."
      />
      <ErrorBox error={error} />
      {admin !== null && (
        <>
          <TeamsPanel admin={admin} />
          <AbsencesPanel admin={admin} />
        </>
      )}
    </div>
  );
}
