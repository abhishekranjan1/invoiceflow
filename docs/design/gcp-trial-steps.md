# Google Cloud trial: steps for the one server

You run these in Cloud Shell (the terminal icon in the console, top right). I never see your account. Replace the CAPITAL words.
Check every price in the console before you confirm.

1. `gcloud config set project PROJECT_ID`
2. `gcloud services enable compute.googleapis.com iap.googleapis.com`
3. `gcloud compute addresses create invoiceflow-ip --region=REGION`  (REGION example: us-central1)
4. Firewall, web: `gcloud compute firewall-rules create invoiceflow-web --allow=tcp:80,tcp:443 --target-tags=invoiceflow --source-ranges=0.0.0.0/0`
5. Firewall, admin through Google's tunnel only: `gcloud compute firewall-rules create invoiceflow-ssh-iap --allow=tcp:22 --target-tags=invoiceflow --source-ranges=35.235.240.0/20`
6. Create the server:
   `gcloud compute instances create invoiceflow --zone=ZONE --machine-type=e2-standard-2 --image-family=ubuntu-2404-lts-amd64 --image-project=ubuntu-os-cloud --boot-disk-size=60GB --boot-disk-type=pd-balanced --tags=invoiceflow --address=invoiceflow-ip --metadata=enable-oslogin=TRUE`
7. Log in: `gcloud compute ssh invoiceflow --zone=ZONE --tunnel-through-iap`
8. On the server, run and paste back: `uname -m`, `lsb_release -d`, `nproc`, `free -h`, `df -h /`
9. Back in Cloud Shell, paste back: `gcloud compute addresses describe invoiceflow-ip --region=REGION --format='value(address)'` and `gcloud compute firewall-rules list --format='table(name,sourceRanges.list(),allowed[].map().firewall_rule().list())'`
10. In the console: Billing, Budgets and alerts, create a budget of USD 300 with email alerts at 25, 50, 75 and 90 percent. Alerts do not stop spending. The limit is that you stay on the Free Trial and never click Upgrade.
11. DNS (after step 9): one record `*.SUBDOMAIN` of type A pointing at the static address.
