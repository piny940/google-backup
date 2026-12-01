terraform {
  backend "s3" {
    bucket       = "google-backup-tfstate.piny940.com"
    key          = "terraform.tfstate"
    region       = "us-east-1"
    use_lockfile = true
  }
}

resource "aws_s3_bucket" "tfstate" {
  bucket = "google-backup-tfstate.piny940.com"
}
