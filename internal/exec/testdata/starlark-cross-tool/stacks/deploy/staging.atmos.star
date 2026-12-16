apps = module.load("../catalog/apps.star")
apps.web_app("storefront-staging", cidr="10.41.0.0/16", ami_id="ami-0fedcba9876543210")
