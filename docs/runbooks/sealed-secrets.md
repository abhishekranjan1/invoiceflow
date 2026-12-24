# Sealed secrets: making the passwords safe to keep in Git

A sealed Secret is encrypted with the cluster's public certificate. Only the controller inside the cluster can decrypt it, so the sealed file is safe to commit. The clear files from `scripts/deploy/make-secrets.sh` never go in Git.

## Once per cluster: get the public certificate (on the server)

The certificate is public, not a secret. On the server (after Argo CD has installed Sealed Secrets):

    kubectl get --raw "/api/v1/namespaces/sealed-secrets/services/http:sealed-secrets-controller:8080/proxy/v1/cert.pem" > sealed-cert.pem

Copy `sealed-cert.pem` to your own machine (print it with `cat` and paste it into a file).

## Back up the sealing key (once, right after install)

Without it, a rebuilt cluster cannot read the committed files and you must make and seal new passwords.

    kubectl -n sealed-secrets get secret -l sealedsecrets.bitnami.com/sealed-secrets-key -o yaml > sealing-key-backup.yaml

Save that file in your password manager, then delete it from the server and your machine. It is as sensitive as the passwords.

## Seal the files (on your own machine)

1. Install `kubeseal` (release page of the sealed-secrets project, a single binary).
2. For every clear file in `~/invoiceflow-secrets/<environment>/` except `passwords.txt`:

       kubeseal --cert sealed-cert.pem --namespace invoiceflow-staging --format yaml < ~/invoiceflow-secrets/staging/<file>.yaml > deploy/secrets/staging/<file>.yaml

   Use `production` for the production files, including `--namespace invoiceflow-production`. A sealed file is bound to the Secret's name and namespace, which the generated files already set.
3. Commit only the files under `deploy/secrets/<environment>/`. Check `git status` shows no file from `~/invoiceflow-secrets`.
4. Delete the clear files once `passwords.txt` is saved in your password manager.

Argo CD applies `deploy/secrets/<environment>/` through the `invoiceflow-<environment>-secrets` Application. Until those files exist the database and Dex pods wait, and Argo CD keeps retrying.

## Changing a password later

Run `make-secrets.sh` into a new folder (or move the old `passwords.txt` away), seal the new files, commit, and let Argo CD apply them. Restart the affected pods. Changing a Postgres password also needs the role changed inside Postgres.
