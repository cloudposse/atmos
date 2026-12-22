terraform {
  required_providers {
    aws = {
      source  = "hashicorp/aws"
      version = "6.52.0"
    }
  }
}

# All services used here resolve inside the private stack network.
provider "aws" {
  region                      = "us-east-1"
  skip_credentials_validation = true
  skip_metadata_api_check     = true
  skip_requesting_account_id  = true
  s3_use_path_style           = true

  endpoints {
    s3  = "http://aws:4566"
    sts = "http://aws:4566"
  }
}

resource "aws_s3_bucket" "hello" {
  bucket = "atlantis-${var.stage}-hello"
}

output "bucket" {
  value = aws_s3_bucket.hello.id
}
